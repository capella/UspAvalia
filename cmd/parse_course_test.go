package cmd

import (
	"os"
	"testing"

	"github.com/PuerkitoBio/goquery"
)

// The section titles of a curriculum ("Disciplinas Obrigatórias") are broken
// over two lines in the page. The parser compared them without collapsing the
// whitespace, found no curriculum table and stored every course with no
// disciplines. Fixture: the discipline table of the live page of course
// 86551-200 (EACH, Bacharelado em Biotecnologia), captured 2026-12-06.
func TestParseCoursePeriodsReadsTheCurriculum(t *testing.T) {
	f, err := os.Open("testdata/grade_curricular_86551.html")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	doc, err := goquery.NewDocumentFromReader(f)
	if err != nil {
		t.Fatal(err)
	}

	periods := parseCoursePeriods(doc)

	first := periods["1"]
	if len(first) == 0 {
		t.Fatalf("no disciplines in the first period; periods found: %d", len(periods))
	}
	if first[0].Codigo != "ACH0021" || first[0].Tipo != "obrigatoria" {
		t.Errorf("first discipline = %+v, want ACH0021, obrigatoria", first[0])
	}

	types := map[string]int{}
	total := 0
	for _, disciplines := range periods {
		for _, discipline := range disciplines {
			types[discipline.Tipo]++
			total++
			if len(discipline.Codigo) != 7 {
				t.Errorf("discipline code %q is not 7 characters long", discipline.Codigo)
			}
		}
	}
	t.Logf("%d periods, %d disciplines, by type: %v", len(periods), total, types)
	if len(periods) < 8 {
		t.Errorf("found %d periods, want the 8 semesters of the course", len(periods))
	}
	if types["obrigatoria"] == 0 || types["optativa_eletiva"] == 0 {
		t.Errorf("disciplines by type = %v, want required and elective ones", types)
	}
}
