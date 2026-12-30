//go:build unix

package ci_test

import (
	"os"
	"reflect"
	"regexp"
	"testing"

	"go.yaml.in/yaml/v4"
)

// TestReleaseWorkflow compares release.yml with spec 015, The workflow: what starts
// it, the rights of each job, and the scripts in their order.
func TestReleaseWorkflow(t *testing.T) {
	data, err := os.ReadFile("../../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		On          any
		Permissions map[string]string
		Jobs        map[string]struct {
			Permissions map[string]string
			Steps       []struct{ Uses, Run string }
		}
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	if want := any(map[string]any{"push": map[string]any{"tags": []any{"v*", "wasm/**", "validators/**"}}}); !reflect.DeepEqual(workflow.On, want) {
		t.Errorf("it starts on %v, want %v", workflow.On, want)
	}
	if workflow.Permissions == nil || len(workflow.Permissions) > 0 {
		t.Errorf("every job has the rights %v, want none", workflow.Permissions)
	}

	type job struct {
		rights  map[string]string
		scripts []string
	}
	got := map[string]job{}
	pinned, called := regexp.MustCompile(`^[a-z/-]+@[0-9a-f]{40}$`), regexp.MustCompile(`sh scripts/([a-z-]+)\.sh`)
	for name, j := range workflow.Jobs {
		var scripts []string
		for _, s := range j.Steps {
			if s.Uses != "" && !pinned.MatchString(s.Uses) {
				t.Errorf("%s: %s is not pinned by commit", name, s.Uses)
			}
			for _, m := range called.FindAllStringSubmatch(s.Run, -1) {
				scripts = append(scripts, m[1])
			}
		}
		got[name] = job{j.Permissions, scripts}
	}
	want := map[string]job{
		"artifact":  {map[string]string{"actions": "read", "contents": "read", "packages": "write"}, []string{"release-check", "oras", "release-artifact"}},
		"gwr":       {map[string]string{"actions": "read", "contents": "write", "packages": "write"}, []string{"release-check", "oras", "catalog-digests", "release-gwr", "release-artifact", "release-publish"}},
		"candidate": {map[string]string{"contents": "read", "packages": "read"}, []string{"oras", "release-verify"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the jobs are\n%v\nwant\n%v", got, want)
	}
}
