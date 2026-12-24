package report

import (
	"encoding/json"
	"testing"
)

func TestReportTool(t *testing.T) {
	tool, err := New()
	if err != nil {
		t.Fatal(err)
	}
	info, err := tool.Info(t.Context())
	if err != nil || info.Name != "get_learning_report" {
		t.Fatalf("info=%v err=%v", info, err)
	}
	schema, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil || len(schema.Required) != 1 || schema.Required[0] != "name" {
		t.Fatalf("only name should be required: %v %v", schema, err)
	}
	for _, tc := range []struct {
		args  string
		name  string
		count int
	}{
		{`{"name":"朵朵","period":"第 9 周"}`, "朵朵", 1},
		{`{"name":" 朵朵 "}`, "朵朵", 3},
		{`{"name":"小明"}`, "小明", 2},
		{`{"name":"不存在"}`, "", 0},
		{`{"name":"朵朵","period":"期末"}`, "", 0},
		{`{}`, "", 0},
	} {
		raw, err := tool.InvokableRun(t.Context(), tc.args)
		if err != nil {
			t.Fatal(err)
		}
		var got result
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatal(err)
		}
		if tc.count == 0 {
			if got.Report != nil || got.Message == "" {
				t.Fatalf("expected a clarification: %s", raw)
			}
		} else if got.Report == nil || got.Report.Name != tc.name || len(got.Report.Exams) != tc.count {
			t.Fatalf("%s: %s", tc.args, raw)
		}
	}
}
