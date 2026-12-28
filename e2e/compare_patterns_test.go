package e2e

import (
	"fmt"
	"strings"
	"testing"
)

func TestCompareToolInputPatternPresence(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), nil, map[string]any{
		"events": rawEvents([]string{evStart, evSettings,
			`{"type":"request","id":"r-1","agent":"caller","tool":"bash","missing":["input"],"equivalent":{"tool":"Bash","missing":["input"]}}`,
			`{"type":"request","id":"r-2","agent":"caller","tool":"read","missing":["input"],"equivalent":{"tool":"Read","missing":["input"]}}`,
			evAnswer, evEnd}),
	})
	variants := []struct{ name, used, before, after string }{
		{"omitted", `"tool":"Bash"`, `"tool":"Bash"`, `"tool":"Read"`},
		{"used", `"tool":"Bash","input_match":""`, `"tool":"Bash"`, `"tool":"Read"`},
		{"before", `"tool":"Bash"`, `"tool":"Bash","input_match":""`, `"tool":"Read"`},
		{"after", `"tool":"Bash"`, `"tool":"Bash"`, `"tool":"Read","input_match":""`},
	}
	ids := map[string]string{}
	for _, v := range variants {
		suite := fmt.Sprintf(`{"version":1,"evals":[
   {"id":1,"prompt":"Use tools.","checks":[{"name":"check","type":"tool_used",%s}]},
   {"id":2,"prompt":"Use tools.","checks":[{"name":"check","type":"tool_order","before":{%s},"after":{%s}}]}]}`, v.used, v.before, v.after)
		s.writeSuite("evals/"+v.name+".json", suite)
		p := s.writePlan("plan-"+v.name+".json", fmt.Sprintf(`{"version":1,"suites":{"geo":{"format":"evalspan","file":"evals/%s.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`, v.name))
		r, out := runConfirmed(t, s, p)
		if out.exit != 0 && out.exit != 3 {
			t.Fatalf("%s run exit %d: %s %s", v.name, out.exit, out.stdout, out.stderr)
		}
		if len(r.Evaluations) != 1 || len(r.Evaluations[0].Trials) != 2 {
			t.Fatalf("%s evaluations: %+v", v.name, r.Evaluations)
		}
		ids[v.name] = r.Evaluations[0].ID
		for _, tr := range r.Evaluations[0].Trials {
			want := "passed"
			if v.name == "used" && tr.Case == "geo:1" || (v.name == "before" || v.name == "after") && tr.Case == "geo:2" {
				want = "inconclusive"
			}
			if f := findingByName(t, tr, "check"); f.Outcome != want {
				t.Errorf("%s %s outcome = %s, want %s", v.name, tr.Case, f.Outcome, want)
			}
		}
	}
	for _, v := range variants {
		for _, pair := range [][2]string{{"omitted", v.name}, {v.name, v.name}} {
			env, res := s.runJSON("compare", ids[pair[0]], ids[pair[1]], "--change", "full-configuration")
			if res.exit != 0 || !env.OK {
				t.Fatalf("compare %v: %d %s", pair, res.exit, res.stdout)
			}
			var rep compareReport
			decodeData(t, env, &rep)
			wantExcluded := 0
			if pair[0] != pair[1] {
				wantExcluded = 1
			}
			if rep.Counts.ExcludedPairs != wantExcluded || rep.Counts.ComparedCases != 2-wantExcluded {
				t.Errorf("compare %v counts %+v excluded %+v", pair, rep.Counts, rep.Excluded)
			}
			if wantExcluded == 1 && (len(rep.Excluded) != 1 || !strings.Contains(strings.ToLower(strings.Join(rep.Excluded[0].Reasons, " ")), "check")) {
				t.Errorf("compare %v exclusion %+v", pair, rep.Excluded)
			}
		}
	}
}
