package report

import (
	_ "embed"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
)

//go:embed students.json
var data []byte

type Exam struct {
	Period  string            `json:"period"`
	Scores  map[string]int    `json:"scores,omitempty"`
	Math    map[string]string `json:"math,omitempty"`
	Comment string            `json:"comment"`
}

type Report struct {
	Name  string `json:"name"`
	Grade string `json:"grade"`
	Exams []Exam `json:"exams"`
}

var loadStudents = sync.OnceValues(func() (map[string]Report, error) {
	var students map[string]Report
	err := json.Unmarshal(data, &students)
	return students, err
})

// StudentNames 供应用配置联网搜索时排除示例学生姓名。
func StudentNames() ([]string, error) {
	students, err := loadStudents()
	return slices.Sorted(maps.Keys(students)), err
}

func lookup(students map[string]Report, req Request) (Report, bool) {
	name := strings.TrimSpace(req.Name)
	result, ok := students[name]
	if !ok {
		return Report{}, false
	}
	result.Name = name
	if period := strings.Join(strings.Fields(req.Period), ""); period != "" {
		for _, exam := range result.Exams {
			if exam.Period == period {
				result.Exams = []Exam{exam}
				return result, true
			}
		}
		return Report{}, false
	}
	return result, true
}
