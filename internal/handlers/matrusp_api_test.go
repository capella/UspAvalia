package handlers

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
	"uspavalia/internal/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func matruspTestServer(t *testing.T) *Server {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1) // every connection to :memory: is a separate database

	if err := db.AutoMigrate(
		&models.Unit{}, &models.Discipline{}, &models.ClassOffering{}, &models.Course{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	future := time.Now().AddDate(0, 6, 0).Format("02/01/2006")
	past := time.Now().AddDate(0, -6, 0).Format("02/01/2006")

	unit := models.Unit{Name: "Instituto de Matemática e Estatística"}
	mustCreate(t, db, &unit)

	current := models.Discipline{Code: "MAC0110", Name: "Introdução à Computação", UnitID: unit.ID,
		Department: "Ciência da Computação", Campus: "São Paulo", CreditsClass: 4}
	ended := models.Discipline{Code: "MAC0122", Name: "Princípios de Algoritmos", UnitID: unit.ID}
	never := models.Discipline{Code: "MAC0999", Name: "Sem Oferecimento", UnitID: unit.ID}
	mustCreate(t, db, &current)
	mustCreate(t, db, &ended)
	mustCreate(t, db, &never)

	mustCreate(t, db, &models.ClassOffering{
		DisciplineID: current.ID, Code: "2027101", EndDate: future, Type: "Teórica",
		Schedules: `[{"dia":"seg","inicio":"08:00","fim":"09:40","professores":["Fulano"]}]`,
		Vacancies: `{"Obrigatória":{"vagas":60,"inscritos":10,"pendentes":0,"matriculados":0}}`,
	})
	mustCreate(t, db, &models.ClassOffering{
		DisciplineID: current.ID, Code: "2027102", EndDate: future, Type: "Teórica",
		Schedules: `[{"dia":"ter","inicio":"19:20","fim":"21:00","professores":[]}]`,
	})
	mustCreate(t, db, &models.ClassOffering{
		DisciplineID: current.ID, Code: "2020101", EndDate: past, Type: "Teórica",
		Schedules: `[{"dia":"qua","inicio":"14:00","fim":"15:40","professores":[]}]`,
	})
	mustCreate(t, db, &models.ClassOffering{
		DisciplineID: ended.ID, Code: "2020102", EndDate: past, Type: "Teórica",
	})

	mustCreate(t, db, &models.Course{
		Code: "45052", Name: "Ciência da Computação", UnitID: unit.ID, Period: "diurno",
		Periods: `{"1":[{"codigo":"MAC0110","tipo":"obrigatoria"}]}`,
	})

	return &Server{db: db}
}

func mustCreate(t *testing.T, db *gorm.DB, value interface{}) {
	t.Helper()
	if err := db.Create(value).Error; err != nil {
		t.Fatalf("create %T: %v", value, err)
	}
}

func matruspGet(handler http.HandlerFunc, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func decodeJSON(t *testing.T, body io.Reader, into interface{}) {
	t.Helper()
	if err := json.NewDecoder(body).Decode(into); err != nil {
		t.Fatalf("decode response: %v", err)
	}
}

func TestMatruspIndexListsOnlyDisciplinesWithCurrentOfferings(t *testing.T) {
	s := matruspTestServer(t)

	rec := matruspGet(s.handleMatruspIndex, "/api/matrusp/index", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var index []matruspIndexEntry
	decodeJSON(t, rec.Body, &index)

	want := []matruspIndexEntry{{
		Code:       "MAC0110",
		Name:       "Introdução à Computação",
		Unit:       "Instituto de Matemática e Estatística",
		Department: "Ciência da Computação",
		Campus:     "São Paulo",
		// The afternoon offering already ended, so "vespertino" is not listed
		Timeframes: []string{"matutino", "noturno"},
	}}
	if !reflect.DeepEqual(index, want) {
		t.Errorf("index = %+v, want %+v", index, want)
	}
}

func TestMatruspIndexETagAndGzip(t *testing.T) {
	s := matruspTestServer(t)

	first := matruspGet(s.handleMatruspIndex, "/api/matrusp/index", nil)
	etag := first.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag header")
	}

	notModified := matruspGet(s.handleMatruspIndex, "/api/matrusp/index",
		map[string]string{"If-None-Match": etag})
	if notModified.Code != http.StatusNotModified {
		t.Errorf("status with matching ETag = %d, want 304", notModified.Code)
	}
	if notModified.Body.Len() != 0 {
		t.Errorf("304 response has a body of %d bytes", notModified.Body.Len())
	}

	compressed := matruspGet(s.handleMatruspIndex, "/api/matrusp/index",
		map[string]string{"Accept-Encoding": "gzip"})
	if got := compressed.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	reader, err := gzip.NewReader(compressed.Body)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	var index []matruspIndexEntry
	decodeJSON(t, reader, &index)
	if len(index) != 1 {
		t.Errorf("gzipped index has %d entries, want 1", len(index))
	}

	// A change to the offerings must produce a new ETag and a rebuilt index
	var discipline models.Discipline
	s.db.Where("code = ?", "MAC0122").First(&discipline)
	mustCreate(t, s.db, &models.ClassOffering{
		DisciplineID: discipline.ID, Code: "2027103",
		EndDate: time.Now().AddDate(0, 6, 0).Format("02/01/2006"),
	})

	updated := matruspGet(s.handleMatruspIndex, "/api/matrusp/index",
		map[string]string{"If-None-Match": etag})
	if updated.Code != http.StatusOK {
		t.Fatalf("status after update = %d, want 200", updated.Code)
	}
	if updated.Header().Get("ETag") == etag {
		t.Error("ETag did not change after the offerings changed")
	}
	decodeJSON(t, updated.Body, &index)
	if len(index) != 2 {
		t.Errorf("index has %d entries after update, want 2", len(index))
	}
}

func TestMatruspDisciplinesReturnsRequestedDetails(t *testing.T) {
	s := matruspTestServer(t)

	rec := matruspGet(s.handleMatruspDisciplines,
		"/api/matrusp/disciplines?codes=MAC0110,MAC0999,NOPE000,MAC0110", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var disciplines []struct {
		Code   string `json:"codigo"`
		Unit   string `json:"unidade"`
		Turmas []struct {
			Code      string                 `json:"codigo"`
			Schedules []map[string]any       `json:"horario"`
			Vacancies map[string]interface{} `json:"vagas"`
		} `json:"turmas"`
	}
	raw := rec.Body.String()
	if err := json.Unmarshal([]byte(raw), &disciplines); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if len(disciplines) != 2 || disciplines[0].Code != "MAC0110" || disciplines[1].Code != "MAC0999" {
		t.Fatalf("disciplines = %+v, want MAC0110 and MAC0999", disciplines)
	}
	if disciplines[0].Unit != "Instituto de Matemática e Estatística" {
		t.Errorf("unit = %q", disciplines[0].Unit)
	}

	// Past offerings are left out
	turmas := disciplines[0].Turmas
	if len(turmas) != 2 || turmas[0].Code != "2027101" || turmas[1].Code != "2027102" {
		t.Fatalf("turmas = %+v, want the two current offerings", turmas)
	}
	if len(turmas[0].Schedules) != 1 || turmas[0].Vacancies["Obrigatória"] == nil {
		t.Errorf("first turma lost its schedule or vacancies: %+v", turmas[0])
	}

	// Offerings stored without vacancies must come out as {} and not null
	var generic []map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &generic); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	second := generic[0]["turmas"].([]interface{})[1].(map[string]interface{})
	if _, ok := second["vagas"].(map[string]interface{}); !ok {
		t.Errorf("vagas = %#v, want an object", second["vagas"])
	}
	if got := generic[1]["turmas"]; got == nil {
		t.Error("turmas is null for a discipline without offerings, want []")
	}
}

func TestMatruspDisciplinesValidatesCodes(t *testing.T) {
	s := matruspTestServer(t)

	if rec := matruspGet(s.handleMatruspDisciplines, "/api/matrusp/disciplines", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("status without codes = %d, want 400", rec.Code)
	}

	codes := "X0"
	for i := 1; i <= matruspMaxCodes; i++ {
		codes += ",X" + string(rune('A'+i%26)) + string(rune('A'+i/26))
	}
	if rec := matruspGet(s.handleMatruspDisciplines, "/api/matrusp/disciplines?codes="+codes, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("status with too many codes = %d, want 400", rec.Code)
	}
}

func TestMatruspCourses(t *testing.T) {
	s := matruspTestServer(t)

	rec := matruspGet(s.handleMatruspCourses, "/api/matrusp/courses", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var courses []struct {
		Code    string `json:"codigo"`
		Unit    string `json:"unidade"`
		Period  string `json:"periodo"`
		Periods map[string][]struct {
			Code string `json:"codigo"`
			Type string `json:"tipo"`
		} `json:"periodos"`
	}
	decodeJSON(t, rec.Body, &courses)

	if len(courses) != 1 || courses[0].Code != "45052" || courses[0].Period != "diurno" {
		t.Fatalf("courses = %+v", courses)
	}
	if courses[0].Unit != "Instituto de Matemática e Estatística" {
		t.Errorf("unit = %q", courses[0].Unit)
	}
	if lectures := courses[0].Periods["1"]; len(lectures) != 1 || lectures[0].Code != "MAC0110" {
		t.Errorf("periods = %+v", courses[0].Periods)
	}

	etag := rec.Header().Get("ETag")
	again := matruspGet(s.handleMatruspCourses, "/api/matrusp/courses",
		map[string]string{"If-None-Match": etag})
	if again.Code != http.StatusNotModified {
		t.Errorf("status with matching ETag = %d, want 304", again.Code)
	}
}
