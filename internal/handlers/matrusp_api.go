package handlers

import (
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"uspavalia/internal/models"

	"github.com/gorilla/mux"
	"github.com/sirupsen/logrus"
)

// MatrUSP API
//
// The client keeps a small search index of every discipline that has current
// class offerings and asks for the full details (class offerings, schedules,
// vacancies) only for the disciplines the user adds to a plan:
//
//	GET /api/matrusp/index                 search index (cached in memory, gzipped)
//	GET /api/matrusp/disciplines?codes=A,B full details for a set of disciplines
//	GET /api/matrusp/discipline/{code}     full details for one discipline
//	GET /api/matrusp/courses               course curricula

const (
	// matruspFormatVersion is part of every ETag. Bump it when the JSON format
	// of a response changes so clients drop what they have cached.
	matruspFormatVersion = "2"

	// matruspMaxCodes limits how many disciplines one details request can ask for.
	matruspMaxCodes = 100

	// matruspGzipMinSize is the smallest response worth compressing.
	matruspGzipMinSize = 1024
)

// matruspIndexEntry is one discipline in the search index.
type matruspIndexEntry struct {
	Code       string   `json:"codigo"`
	Name       string   `json:"nome"`
	Unit       string   `json:"unidade"`
	Department string   `json:"departamento"`
	Campus     string   `json:"campus"`
	Timeframes []string `json:"periodos"`
}

// matruspSchedule is the part of a stored schedule needed to tell when a
// class takes place.
type matruspSchedule struct {
	Start string `json:"inicio"`
	End   string `json:"fim"`
}

// matruspIndexCache holds the last search index built, already serialized.
type matruspIndexCache struct {
	mu   sync.Mutex
	etag string
	body []byte
	gzip []byte
}

// GET /api/matrusp/index - Search index of disciplines with current offerings
func (s *Server) handleMatruspIndex(w http.ResponseWriter, r *http.Request) {
	etag := s.matruspETag("index",
		s.tableVersion(&models.ClassOffering{}),
		s.tableVersion(&models.Discipline{}),
		time.Now().Format("2006-01-02"), // offerings drop out of the index as they end
	)

	if matruspNotModified(w, r, etag) {
		return
	}

	cache := &s.matruspIndex
	cache.mu.Lock()
	if cache.etag != etag {
		body, err := s.buildMatruspIndex()
		if err != nil {
			cache.mu.Unlock()
			logrus.WithError(err).Error("Failed to build MatrUSP index")
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		cache.etag, cache.body, cache.gzip = etag, body, gzipBytes(body)
	}
	body, gz := cache.body, cache.gzip
	cache.mu.Unlock()

	writeMatruspJSON(w, r, etag, body, gz)
}

// buildMatruspIndex returns the serialized search index.
func (s *Server) buildMatruspIndex() ([]byte, error) {
	var offerings []models.ClassOffering
	if err := s.db.Select("discipline_id", "end_date", "schedules").
		Find(&offerings).Error; err != nil {
		return nil, err
	}

	// Timeframes of the current offerings of each discipline. A discipline is
	// in this map only if it has at least one current offering.
	now := time.Now()
	timeframes := make(map[uint]map[string]bool)
	for i := range offerings {
		offering := &offerings[i]
		if offeringEnded(offering, now) {
			continue
		}
		set := timeframes[offering.DisciplineID]
		if set == nil {
			set = make(map[string]bool)
			timeframes[offering.DisciplineID] = set
		}
		addScheduleTimeframes(set, offering.Schedules)
	}

	var disciplines []models.Discipline
	if err := s.db.Select("id", "code", "name", "unit_id", "department", "campus").
		Preload("Unit").
		Order("code").
		Find(&disciplines).Error; err != nil {
		return nil, err
	}

	index := make([]matruspIndexEntry, 0, len(timeframes))
	for i := range disciplines {
		disc := &disciplines[i]
		set, ok := timeframes[disc.ID]
		if !ok {
			continue
		}

		entry := matruspIndexEntry{
			Code:       disc.Code,
			Name:       disc.Name,
			Unit:       disc.Unit.Name,
			Department: disc.Department,
			Campus:     disc.Campus,
			Timeframes: make([]string, 0, len(set)),
		}
		for _, timeframe := range []string{"matutino", "vespertino", "noturno"} {
			if set[timeframe] {
				entry.Timeframes = append(entry.Timeframes, timeframe)
			}
		}
		index = append(index, entry)
	}

	return json.Marshal(index)
}

// addScheduleTimeframes adds to set the timeframes (matutino, vespertino,
// noturno) covered by a JSON-encoded list of schedules.
func addScheduleTimeframes(set map[string]bool, schedulesJSON string) {
	var schedules []matruspSchedule
	if err := json.Unmarshal([]byte(schedulesJSON), &schedules); err != nil {
		return
	}

	for _, schedule := range schedules {
		if hour, ok := scheduleHour(schedule.Start); ok {
			switch {
			case hour < 12:
				set["matutino"] = true
			case hour < 18:
				set["vespertino"] = true
			default:
				set["noturno"] = true
			}
		}
		if hour, ok := scheduleHour(schedule.End); ok {
			switch {
			case hour > 19:
				set["noturno"] = true
			case hour > 13:
				set["vespertino"] = true
			default:
				set["matutino"] = true
			}
		}
	}
}

// scheduleHour returns the hour of a time in HH:MM format.
func scheduleHour(value string) (int, bool) {
	if len(value) < 2 {
		return 0, false
	}
	hour, err := strconv.Atoi(value[:2])
	return hour, err == nil
}

// GET /api/matrusp/disciplines?codes=A,B,C - Full details for a set of disciplines
func (s *Server) handleMatruspDisciplines(w http.ResponseWriter, r *http.Request) {
	var codes []string
	seen := make(map[string]bool)
	for _, code := range strings.Split(r.URL.Query().Get("codes"), ",") {
		code = strings.TrimSpace(code)
		if code != "" && !seen[code] {
			seen[code] = true
			codes = append(codes, code)
		}
	}

	if len(codes) == 0 {
		http.Error(w, "Missing codes parameter", http.StatusBadRequest)
		return
	}
	if len(codes) > matruspMaxCodes {
		http.Error(w, fmt.Sprintf("At most %d codes per request", matruspMaxCodes), http.StatusBadRequest)
		return
	}

	var disciplines []models.Discipline
	if err := s.db.Preload("Unit").
		Preload("ClassOfferings").
		Where("code IN ?", codes).
		Order("code").
		Find(&disciplines).Error; err != nil {
		logrus.WithError(err).Error("Failed to load MatrUSP disciplines")
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	result := make([]map[string]interface{}, len(disciplines))
	for i := range disciplines {
		result[i] = s.disciplineToMatruspFormat(&disciplines[i])
	}

	s.writeMatruspValue(w, r, result)
}

// GET /api/matrusp/discipline/:code - Return specific discipline
func (s *Server) handleMatruspDiscipline(w http.ResponseWriter, r *http.Request) {
	code := mux.Vars(r)["code"]

	var discipline models.Discipline
	err := s.db.Preload("Unit").
		Preload("ClassOfferings").
		Where("code = ?", code).
		First(&discipline).Error

	if err != nil {
		http.Error(w, "Discipline not found", http.StatusNotFound)
		return
	}

	s.writeMatruspValue(w, r, s.disciplineToMatruspFormat(&discipline))
}

// GET /api/matrusp/courses - Course curricula
func (s *Server) handleMatruspCourses(w http.ResponseWriter, r *http.Request) {
	etag := s.matruspETag("courses", s.tableVersion(&models.Course{}))
	if matruspNotModified(w, r, etag) {
		return
	}

	var courses []models.Course
	if err := s.db.Preload("Unit").Order("code").Find(&courses).Error; err != nil {
		logrus.WithError(err).Error("Failed to load MatrUSP courses")
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	result := make([]map[string]interface{}, 0, len(courses))
	for i := range courses {
		course := &courses[i]

		periods := json.RawMessage(course.Periods)
		if !json.Valid(periods) {
			periods = json.RawMessage("{}")
		}

		result = append(result, map[string]interface{}{
			"codigo":   course.Code,
			"nome":     course.Name,
			"unidade":  course.Unit.Name,
			"periodo":  course.Period,
			"periodos": periods,
		})
	}

	body, err := json.Marshal(result)
	if err != nil {
		logrus.WithError(err).Error("Failed to encode MatrUSP courses")
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	writeMatruspJSON(w, r, etag, body, nil)
}

func (s *Server) disciplineToMatruspFormat(disc *models.Discipline) map[string]interface{} {
	// Parse turmas and filter out past offerings
	turmas := make([]map[string]interface{}, 0)
	now := time.Now()

	for i := range disc.ClassOfferings {
		offering := &disc.ClassOfferings[i]
		if offeringEnded(offering, now) {
			continue
		}

		// The client expects a list and an object, never null
		horario := []interface{}{}
		vagas := map[string]interface{}{}

		if err := json.Unmarshal([]byte(offering.Schedules), &horario); err != nil || horario == nil {
			horario = []interface{}{}
		}
		if err := json.Unmarshal([]byte(offering.Vacancies), &vagas); err != nil || vagas == nil {
			vagas = map[string]interface{}{}
		}

		turmas = append(turmas, map[string]interface{}{
			"codigo":         offering.Code,
			"codigo_teorica": offering.TheoreticalCode,
			"inicio":         offering.StartDate,
			"fim":            offering.EndDate,
			"tipo":           offering.Type,
			"observacoes":    offering.Notes,
			"horario":        horario,
			"vagas":          vagas,
		})
	}

	unitName := ""
	if disc.Unit.ID > 0 {
		unitName = disc.Unit.Name
	}

	return map[string]interface{}{
		"codigo":            disc.Code,
		"nome":              disc.Name,
		"unidade":           unitName,
		"departamento":      disc.Department,
		"campus":            disc.Campus,
		"objetivos":         disc.Objectives,
		"programa_resumido": disc.Summary,
		"creditos_aula":     disc.CreditsClass,
		"creditos_trabalho": disc.CreditsWork,
		"turmas":            turmas,
	}
}

// offeringEnded reports whether a class offering ended before now. Offerings
// without a valid end date are considered current.
func offeringEnded(offering *models.ClassOffering, now time.Time) bool {
	if offering.EndDate == "" {
		return false
	}
	endDate, err := parseDate(offering.EndDate)
	return err == nil && endDate.Before(now)
}

// parseDate parses a date in DD/MM/YYYY format
func parseDate(dateStr string) (time.Time, error) {
	return time.Parse("02/01/2006", dateStr)
}

// tableVersion returns a string that changes whenever rows of the model's
// table are added, removed or updated.
func (s *Server) tableVersion(model interface{}) string {
	var count int64
	s.db.Model(model).Count(&count)

	// Read the newest timestamp from a row instead of using MAX(updated_at):
	// SQLite returns aggregates as text, which does not scan into a time.Time.
	var newest struct{ UpdatedAt time.Time }
	s.db.Model(model).Select("updated_at").Order("updated_at DESC").Limit(1).Scan(&newest)

	return fmt.Sprintf("%d@%s", count, newest.UpdatedAt.UTC().Format(time.RFC3339Nano))
}

// matruspETag builds an ETag from the parts that identify a response.
func (s *Server) matruspETag(parts ...string) string {
	sum := md5.Sum([]byte(matruspFormatVersion + "|" + strings.Join(parts, "|")))
	return fmt.Sprintf(`"%x"`, sum)
}

// matruspNotModified answers with 304 Not Modified, and returns true, when
// the client already has the response identified by etag.
func matruspNotModified(w http.ResponseWriter, r *http.Request, etag string) bool {
	match := strings.TrimPrefix(strings.TrimSpace(r.Header.Get("If-None-Match")), "W/")
	if match == "" || match != etag {
		return false
	}
	w.Header().Set("ETag", etag)
	w.WriteHeader(http.StatusNotModified)
	return true
}

// writeMatruspValue encodes value as JSON and writes it, using a hash of the
// content as ETag.
func (s *Server) writeMatruspValue(w http.ResponseWriter, r *http.Request, value interface{}) {
	body, err := json.Marshal(value)
	if err != nil {
		logrus.WithError(err).Error("Failed to encode MatrUSP response")
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	etag := fmt.Sprintf(`"%x"`, md5.Sum(body))
	if matruspNotModified(w, r, etag) {
		return
	}
	writeMatruspJSON(w, r, etag, body, nil)
}

// writeMatruspJSON writes a JSON response. See writeMatruspResponse.
func writeMatruspJSON(w http.ResponseWriter, r *http.Request, etag string, body, gz []byte) {
	writeMatruspResponse(w, r, "application/json", etag, body, gz)
}

// writeMatruspResponse writes a response, gzipped when the client accepts it.
// gz may hold the body already compressed; otherwise it is compressed here.
func writeMatruspResponse(w http.ResponseWriter, r *http.Request, contentType, etag string, body, gz []byte) {
	header := w.Header()
	header.Set("ETag", etag)
	header.Set("Content-Type", contentType)
	header.Set("Cache-Control", "no-cache") // always revalidate; the ETag makes that cheap
	header.Set("Vary", "Accept-Encoding")

	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		if gz == nil && len(body) >= matruspGzipMinSize {
			gz = gzipBytes(body)
		}
		if gz != nil {
			header.Set("Content-Encoding", "gzip")
			body = gz
		}
	}

	header.Set("Content-Length", strconv.Itoa(len(body)))
	if _, err := w.Write(body); err != nil {
		logrus.WithError(err).Debug("Failed to write MatrUSP response")
	}
}

func gzipBytes(data []byte) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	gz.Write(data)
	gz.Close()
	return buf.Bytes()
}
