package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRefProtection(t *testing.T) {
	var pol policy
	if err := json.Unmarshal([]byte(`{
		"ref_protection": {"owner": "owner"},
		"ruleset": {"bypass_users": ["owner"]},
		"repos": {
			"ci-only": {"ruleset": {"bypass_apps": [2]}},
			"publisher": {"terraform_sync": {"app_id": 2}}
		}
	}`), &pol); err != nil {
		t.Fatal(err)
	}
	// A CI exception alone must not grant signing or tag permissions.
	policy := mergedRepoPolicy(pol, "ci-only").Protection
	ownerID, appID := int64(1), int64(2)
	users := map[string]int64{"owner": ownerID}
	owner := []bypassActor{{ActorType: "User", ActorID: &ownerID, Mode: "always"}}
	app := []bypassActor{{ActorType: "Integration", ActorID: &appID, Mode: "always"}}
	branch := conditions{RefName: refNameCondition{Include: []string{"~DEFAULT_BRANCH"}}}
	tags := conditions{RefName: refNameCondition{Include: []string{"~ALL"}}}
	sets := []ruleset{
		{Name: "main-sign", Target: "branch", Enforcement: "active", Conditions: branch, Rules: []rule{{Type: "required_signatures"}}, BypassActors: []bypassActor{}},
		{Name: "main-protect", Target: "branch", Enforcement: "active", Conditions: branch, Rules: []rule{{Type: "non_fast_forward"}, {Type: "deletion"}}, BypassActors: owner},
		{Name: "tag-protect", Target: "tag", Enforcement: "active", Conditions: tags, Rules: []rule{{Type: "deletion"}, {Type: "update"}}, BypassActors: owner},
		{Name: "tag-push", Target: "tag", Enforcement: "active", Conditions: tags, Rules: []rule{{Type: "creation"}}, BypassActors: owner},
	}
	if issues := auditProtection(sets, "main", policy, users); len(issues) != 0 {
		t.Fatal(issues)
	}
	for _, tc := range []struct {
		index  int
		actors []bypassActor
		want   string
	}{
		{0, owner, "branch/required_signatures"},
		{0, app, "branch/required_signatures"},
		{0, nil, "cannot inspect"},
		{1, []bypassActor{}, "branch/non_fast_forward"},
		{2, app, "tag/deletion"},
		{3, app, "tag/creation"},
	} {
		original := sets[tc.index].BypassActors
		sets[tc.index].BypassActors = tc.actors
		issues := auditProtection(sets, "main", policy, users)
		if !strings.Contains(strings.Join(issues, "\n"), tc.want) {
			t.Errorf("want %q, got %v", tc.want, issues)
		}
		sets[tc.index].BypassActors = original
	}
	policy = mergedRepoPolicy(pol, "publisher").Protection
	sets[3].BypassActors = append(owner, app...)
	if issues := auditProtection(sets, "main", policy, users); len(issues) != 0 {
		t.Fatal(issues)
	}
	sets[0].BypassActors = app
	if issues := auditProtection(sets, "main", policy, users); len(issues) == 0 {
		t.Fatal("publisher must not bypass signing")
	}
}
