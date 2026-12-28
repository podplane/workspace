package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

type policy struct {
	Organizations organizationPolicy    `json:"organizations"`
	Repository    repositoryPolicy      `json:"repository"`
	Ruleset       rulesetPolicy         `json:"ruleset"`
	Protection    refProtection         `json:"ref_protection"`
	Repos         map[string]repoPolicy `json:"repos"`
}

type repoPolicy struct {
	Skip                 bool              `json:"skip"`
	DesiredDefaultBranch string            `json:"-"`
	Repository           *repositoryPolicy `json:"repository"`
	Ruleset              *rulesetPolicy    `json:"ruleset"`
	Protection           refProtection     `json:"-"`
	TerraformSync        *struct {
		AppID         int64 `json:"app_id"`
		DeployKeys    bool  `json:"deploy_keys"`
		AllowUnsigned bool  `json:"allow_unsigned"`
	} `json:"terraform_sync"`
}

// bypassPolicy lists the only actors a ruleset may let bypass it.
type bypassPolicy struct {
	Users []string `json:"bypass_users"`
	// Apps are GitHub App IDs, for release automation
	Apps       []int64 `json:"bypass_apps"`
	DeployKeys bool    `json:"bypass_deploy_keys"`
}

type organizationPolicy struct {
	DCOApp *dcoAppPolicy `json:"dco_app"`
	// Teams maps each team in contributors.json to its GitHub team name
	Teams            map[string]string       `json:"teams"`
	RepositoryAccess *repositoryAccessPolicy `json:"repository_access"`
}

// contributorsFile is contributors.json: every Podplane contributor and the
// teams they belong to in every org.
type contributorsFile struct {
	Contributors []struct {
		GitHub string   `json:"github"`
		Teams  []string `json:"teams"`
	} `json:"contributors"`
}

type dcoAppPolicy struct {
	Required            *bool  `json:"required"`
	Slug                string `json:"slug"`
	RepositorySelection string `json:"repository_selection"`
}

type repositoryAccessPolicy struct {
	Teams                    []teamAccessPolicy `json:"teams"`
	AllowOtherTeams          *bool              `json:"allow_other_teams"`
	AllowDirectCollaborators *bool              `json:"allow_direct_collaborators"`
}

type teamAccessPolicy struct {
	// Team is a key of organizationPolicy.Teams, which sets Name
	Team       string `json:"team"`
	Name       string `json:"name"`
	Slug       string `json:"slug"`
	Permission string `json:"permission"`
}

type repositoryPolicy struct {
	DefaultBranch string             `json:"default_branch"`
	Visibility    *string            `json:"visibility"`
	Features      featuresPolicy     `json:"features"`
	Releases      releasesPolicy     `json:"releases"`
	PullRequests  pullRequestsPolicy `json:"pull_requests"`
	Commits       commitsPolicy      `json:"commits"`
	Actions       actionsPolicy      `json:"actions"`
	Security      securityPolicy     `json:"security"`
	CodeOwners    codeOwnersPolicy   `json:"codeowners"`
}

type actionsPolicy struct {
	DefaultWorkflowPermissions   *string `json:"default_workflow_permissions"`
	CanApprovePullRequestReviews *bool   `json:"can_approve_pull_request_reviews"`
	SHAPinningRequired           *bool   `json:"sha_pinning_required"`
	ForkPRApprovalPolicy         *string `json:"fork_pr_approval_policy"`
	SelfHostedRunners            *bool   `json:"self_hosted_runners"`
}

type securityPolicy struct {
	DependabotAlerts              *bool `json:"dependabot_alerts"`
	DependabotSecurityUpdates     *bool `json:"dependabot_security_updates"`
	SecretScanning                *bool `json:"secret_scanning"`
	SecretScanningPushProtection  *bool `json:"secret_scanning_push_protection"`
	PrivateVulnerabilityReporting *bool `json:"private_vulnerability_reporting"`
	CodeScanningDefaultSetup      *bool `json:"code_scanning_default_setup"`
}

type codeOwnersPolicy struct {
	Required *bool `json:"required"`
	// DefaultOwner is a key of organizationPolicy.Teams. .github/CODEOWNERS must
	// have a * rule, and that team in every rule.
	DefaultOwner string `json:"default_owner"`
}

type refProtection struct {
	Owner   string       `json:"owner"`
	Signing bypassPolicy `json:"-"`
	TagPush bypassPolicy `json:"-"`
}

type featuresPolicy struct {
	HasWiki        *bool `json:"has_wiki"`
	HasIssues      *bool `json:"has_issues"`
	HasProjects    *bool `json:"has_projects"`
	HasDiscussions *bool `json:"has_discussions"`
}

type releasesPolicy struct {
	Immutable *bool `json:"immutable"`
}

type pullRequestsPolicy struct {
	CreationPolicy           *string `json:"creation_policy"`
	AllowMergeCommit         *bool   `json:"allow_merge_commit"`
	AllowSquashMerge         *bool   `json:"allow_squash_merge"`
	AllowRebaseMerge         *bool   `json:"allow_rebase_merge"`
	AllowAutoMerge           *bool   `json:"allow_auto_merge"`
	DeleteBranchOnMerge      *bool   `json:"delete_branch_on_merge"`
	AllowUpdateBranch        *bool   `json:"allow_update_branch"`
	MergeCommitTitle         *string `json:"merge_commit_title"`
	MergeCommitMessage       *string `json:"merge_commit_message"`
	SquashMergeCommitTitle   *string `json:"squash_merge_commit_title"`
	SquashMergeCommitMessage *string `json:"squash_merge_commit_message"`
}

type commitsPolicy struct {
	WebCommitSignoffRequired *bool `json:"web_commit_signoff_required"`
}

type rulesetPolicy struct {
	Required *bool `json:"required"`
	// Direct push actors must be able to bypass the workflow rules.
	bypassPolicy
	Name        string      `json:"name"`
	Target      string      `json:"target"`
	Enforcement string      `json:"enforcement"`
	IncludeRefs []string    `json:"include_refs"`
	Rules       rulesPolicy `json:"rules"`
}

type rulesPolicy struct {
	PullRequest          *pullRequestPolicy          `json:"pull_request"`
	RequiredStatusChecks *requiredStatusChecksPolicy `json:"required_status_checks"`
}

type pullRequestPolicy struct {
	RequiredApprovingReviewCount int  `json:"required_approving_review_count"`
	DismissStaleReviewsOnPush    bool `json:"dismiss_stale_reviews_on_push"`
	RequireCodeOwnerReview       bool `json:"require_code_owner_review"`
	RequireLastPushApproval      bool `json:"require_last_push_approval"`
	// One more approval when Copilot opens a pull request under its own identity
	RequireExtraApprovalForUnattributedChanges bool `json:"require_extra_approval_for_unattributed_changes"`
	// Exactly these merge methods, if set
	AllowedMergeMethods []string `json:"allowed_merge_methods"`
}

type requiredStatusChecksPolicy struct {
	Required bool     `json:"required"`
	Checks   []string `json:"checks"`
}

type repoInfo struct {
	FullName                  string `json:"full_name"`
	DefaultBranch             string `json:"default_branch"`
	Archived                  bool   `json:"archived"`
	Disabled                  bool   `json:"disabled"`
	Visibility                string `json:"visibility"`
	HasWiki                   bool   `json:"has_wiki"`
	HasIssues                 bool   `json:"has_issues"`
	HasProjects               bool   `json:"has_projects"`
	HasDiscussions            bool   `json:"has_discussions"`
	PullRequestCreationPolicy string `json:"pull_request_creation_policy"`
	AllowMergeCommit          bool   `json:"allow_merge_commit"`
	AllowSquashMerge          bool   `json:"allow_squash_merge"`
	AllowRebaseMerge          bool   `json:"allow_rebase_merge"`
	AllowAutoMerge            bool   `json:"allow_auto_merge"`
	DeleteBranchOnMerge       bool   `json:"delete_branch_on_merge"`
	AllowUpdateBranch         bool   `json:"allow_update_branch"`
	MergeCommitTitle          string `json:"merge_commit_title"`
	MergeCommitMessage        string `json:"merge_commit_message"`
	SquashMergeCommitTitle    string `json:"squash_merge_commit_title"`
	SquashMergeCommitMessage  string `json:"squash_merge_commit_message"`
	WebCommitSignoffRequired  bool   `json:"web_commit_signoff_required"`
	// SecurityAndAnalysis is only returned to repository admins
	SecurityAndAnalysis *struct {
		DependabotSecurityUpdates    securityStatus `json:"dependabot_security_updates"`
		SecretScanning               securityStatus `json:"secret_scanning"`
		SecretScanningPushProtection securityStatus `json:"secret_scanning_push_protection"`
	} `json:"security_and_analysis"`
}

type securityStatus struct {
	Status string `json:"status"`
}

func (s securityStatus) enabled() bool { return s.Status == "enabled" }

type actionsPermissions struct {
	SHAPinningRequired bool `json:"sha_pinning_required"`
}

type workflowPermissions struct {
	DefaultWorkflowPermissions   string `json:"default_workflow_permissions"`
	CanApprovePullRequestReviews bool   `json:"can_approve_pull_request_reviews"`
}

type forkPRApproval struct {
	ApprovalPolicy string `json:"approval_policy"`
}

type runners struct {
	TotalCount int `json:"total_count"`
}

type enabledSetting struct {
	Enabled bool `json:"enabled"`
}

type codeScanningDefaultSetup struct {
	State string `json:"state"`
}

type codeOwnersErrors struct {
	Errors []struct {
		Line    int    `json:"line"`
		Kind    string `json:"kind"`
		Message string `json:"message"`
	} `json:"errors"`
}

type immutableReleases struct {
	Enabled bool `json:"enabled"`
}

type orgInstallations struct {
	Installations []orgInstallation `json:"installations"`
}

type orgInstallation struct {
	AppSlug             string `json:"app_slug"`
	RepositorySelection string `json:"repository_selection"`
	App                 struct {
		Slug string `json:"slug"`
	} `json:"app"`
}

type repoTeam struct {
	Name       string `json:"name"`
	Slug       string `json:"slug"`
	Permission string `json:"permission"`
}

type repoCollaborator struct {
	Login string `json:"login"`
}

type teamMember struct {
	Login string `json:"login"`
}

type ruleset struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	Target      string     `json:"target"`
	Enforcement string     `json:"enforcement"`
	Conditions  conditions `json:"conditions"`
	Rules       []rule     `json:"rules"`
	// BypassActors is only returned by the single-ruleset endpoint
	BypassActors []bypassActor `json:"bypass_actors"`
}

type bypassActor struct {
	Mode      string `json:"bypass_mode"`
	ActorID   *int64 `json:"actor_id"`
	ActorType string `json:"actor_type"`
}

type conditions struct {
	RefName refNameCondition `json:"ref_name"`
}

type refNameCondition struct {
	Include []string `json:"include"`
	Exclude []string `json:"exclude"`
}

type rule struct {
	Type       string         `json:"type"`
	Parameters map[string]any `json:"parameters"`
}

// main parses command-line flags and runs the GitHub repository ruleset audit.
func main() {
	policyPath := flag.String("policy", "github-policy.jsonc", "path to GitHub audit policy")
	makefilePath := flag.String("makefile", "Makefile", "path to Makefile containing REPOS")
	contributorsPath := flag.String("contributors", "contributors.json", "path to contributors and their teams")
	flag.Parse()

	if err := run(*policyPath, *makefilePath, *contributorsPath); err != nil {
		fmt.Fprintf(os.Stderr, "github-audit: %v\n", err)
		os.Exit(2)
	}
}

// run loads policy and repository inventory, audits organizations and repositories, and prints the summary report.
func run(policyPath, makefilePath, contributorsPath string) error {
	pol, err := loadPolicy(policyPath)
	if err != nil {
		return err
	}
	teamMembers, err := loadContributors(contributorsPath, pol.Organizations.Teams)
	if err != nil {
		return err
	}
	repos, err := loadRepos(makefilePath)
	if err != nil {
		return err
	}
	if len(repos) == 0 {
		return fmt.Errorf("no repositories found in %s", makefilePath)
	}
	if err := checkGH(); err != nil {
		return err
	}
	userIDs, err := lookupUserIDs(append(slices.Clone(pol.Ruleset.Users), pol.Protection.Owner))
	if err != nil {
		return err
	}

	orgs := orgsFromRepos(repos)
	repoGroups := reposByOrg(repos)
	orgFailures := 0
	orgErrors := 0
	for _, org := range orgs {
		issues, err := auditOrg(org, repoGroups[org], pol.Organizations, teamMembers)
		if err != nil {
			orgErrors++
			printResult("ERR", "org/"+org, []string{err.Error()})
			continue
		}
		if len(issues) == 0 {
			printResult("OK", "org/"+org, []string{"compliant"})
			continue
		}
		orgFailures++
		printResult("FAIL", "org/"+org, issues)
	}
	if len(orgs) > 0 {
		fmt.Println()
	}

	failures := 0
	errorsSeen := 0
	for _, repo := range repos {
		repoPol := mergedRepoPolicy(pol, repo)
		if repoPol.Skip {
			printResult("SKIP", repo, []string{"skipped by policy"})
			continue
		}

		issues, err := auditRepo(repo, repoPol, pol.Organizations.Teams, userIDs)
		if err != nil {
			errorsSeen++
			printResult("ERR", repo, []string{err.Error()})
			continue
		}
		if len(issues) == 0 {
			printResult("OK", repo, []string{"compliant"})
			continue
		}
		failures++
		printResult("FAIL", repo, issues)
	}

	fmt.Println()
	fmt.Printf("Audited %d organizations: %d compliant, %d non-compliant, %d errors.\n", len(orgs), len(orgs)-orgFailures-orgErrors, orgFailures, orgErrors)
	fmt.Printf("Audited %d repositories: %d compliant, %d non-compliant, %d errors.\n", len(repos), len(repos)-failures-errorsSeen, failures, errorsSeen)
	if orgFailures > 0 || orgErrors > 0 || failures > 0 || errorsSeen > 0 {
		os.Exit(1)
	}
	return nil
}

// loadPolicy reads a JSONC policy file and fills default values for omitted fields.
func loadPolicy(path string) (policy, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return policy{}, fmt.Errorf("read policy: %w", err)
	}
	data, err = stripJSONComments(data)
	if err != nil {
		return policy{}, fmt.Errorf("parse policy comments: %w", err)
	}
	var pol policy
	if err := json.Unmarshal(data, &pol); err != nil {
		return policy{}, fmt.Errorf("parse policy: %w", err)
	}
	if pol.Repository.DefaultBranch == "" {
		pol.Repository.DefaultBranch = "main"
	}
	if pol.Organizations.DCOApp != nil {
		if pol.Organizations.DCOApp.Slug == "" {
			pol.Organizations.DCOApp.Slug = "dco"
		}
		if pol.Organizations.DCOApp.RepositorySelection == "" {
			pol.Organizations.DCOApp.RepositorySelection = "all"
		}
	}
	if pol.Organizations.RepositoryAccess != nil {
		for i := range pol.Organizations.RepositoryAccess.Teams {
			team := &pol.Organizations.RepositoryAccess.Teams[i]
			if team.Team != "" {
				name, ok := pol.Organizations.Teams[team.Team]
				if !ok {
					return policy{}, fmt.Errorf("repository_access team %q isn't in organizations.teams", team.Team)
				}
				team.Name = name
			}
			if team.Slug == "" {
				team.Slug = teamSlug(team.Name)
			}
			team.Permission = githubPermission(team.Permission)
		}
	}
	if pol.Ruleset.Target == "" {
		pol.Ruleset.Target = "branch"
	}
	if pol.Ruleset.Enforcement == "" {
		pol.Ruleset.Enforcement = "active"
	}
	if len(pol.Ruleset.IncludeRefs) == 0 {
		pol.Ruleset.IncludeRefs = []string{"~DEFAULT_BRANCH"}
	}
	if pol.Ruleset.Required == nil {
		pol.Ruleset.Required = boolPtr(true)
	}
	return pol, nil
}

// loadContributors reads contributors.json and returns each team's members, by the team's key
// in teams. Every contributor must be in the contributors team.
func loadContributors(path string, teams map[string]string) (map[string][]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read contributors: %w", err)
	}
	var file contributorsFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	members := map[string][]string{}
	for team := range teams {
		members[team] = nil
	}
	seen := map[string]bool{}
	for _, c := range file.Contributors {
		login := strings.ToLower(c.GitHub)
		if login == "" || seen[login] {
			return nil, fmt.Errorf("%s: empty or duplicate github handle %q", path, c.GitHub)
		}
		seen[login] = true
		if !slices.Contains(c.Teams, "contributors") {
			return nil, fmt.Errorf("%s: %s isn't in the contributors team", path, c.GitHub)
		}
		for _, team := range c.Teams {
			if _, ok := teams[team]; !ok {
				return nil, fmt.Errorf("%s: %s is in team %q, which isn't in organizations.teams", path, c.GitHub, team)
			}
			members[team] = append(members[team], login)
		}
	}
	return members, nil
}

// loadRepos extracts the managed GitHub repository list from the Makefile REPOS block.
func loadRepos(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read repos from %s: %w", path, err)
	}
	match := regexp.MustCompile(`(?ms)^REPOS\s*:=\s*\\\n(?P<body>.*?)(?:\n\S|\z)`).FindSubmatch(data)
	if match == nil {
		return nil, fmt.Errorf("REPOS block not found in %s", path)
	}
	body := string(match[1])
	var repos []string
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimSuffix(line, "\\")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		repos = append(repos, line)
	}
	sort.Strings(repos)
	return repos, nil
}

// checkGH verifies that the GitHub CLI is installed and authenticated for github.com.
func checkGH() error {
	if _, err := exec.LookPath("gh"); err != nil {
		return errors.New("gh CLI is required; install it and run `gh auth login`")
	}
	cmd := exec.Command("gh", "auth", "status", "-h", "github.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("gh is not authenticated for github.com; run `gh auth login`: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// mergedRepoPolicy combines the global policy with any per-repository override.
func mergedRepoPolicy(pol policy, repo string) repoPolicy {
	ruleset := pol.Ruleset
	repository := pol.Repository
	merged := repoPolicy{DesiredDefaultBranch: repository.DefaultBranch, Repository: &repository, Ruleset: &ruleset, Protection: pol.Protection}
	if override, ok := pol.Repos[repo]; ok {
		merged.Skip = override.Skip
		if override.Repository != nil {
			repository = mergeRepositoryPolicy(repository, *override.Repository)
			merged.Repository = &repository
			if repository.DefaultBranch != "" {
				merged.DesiredDefaultBranch = repository.DefaultBranch
			}
		}
		if override.Ruleset != nil {
			ruleset = mergeRulesetPolicy(ruleset, *override.Ruleset)
			merged.Ruleset = &ruleset
		}
		if sync := override.TerraformSync; sync != nil {
			// Never copy the CI bypass list into signing: it includes people.
			actor := bypassPolicy{DeployKeys: sync.DeployKeys}
			if sync.AppID > 0 {
				actor.Apps = []int64{sync.AppID}
			}
			ruleset.bypassPolicy = mergeBypassPolicy(ruleset.bypassPolicy, actor)
			merged.Protection.TagPush = actor
			if sync.AllowUnsigned {
				merged.Protection.Signing = actor
			}
		}
	}
	return merged
}

// mergeBypassPolicy overlays set bypass settings from override onto base.
func mergeBypassPolicy(base, override bypassPolicy) bypassPolicy {
	if override.Users != nil {
		base.Users = override.Users
	}
	if override.Apps != nil {
		base.Apps = override.Apps
	}
	if override.DeployKeys {
		base.DeployKeys = true
	}
	return base
}

// mergeRulesetPolicy overlays set ruleset settings from override onto base.
func mergeRulesetPolicy(base, override rulesetPolicy) rulesetPolicy {
	if override.Required != nil {
		base.Required = override.Required
	}
	if override.Name != "" {
		base.Name = override.Name
	}
	if override.Target != "" {
		base.Target = override.Target
	}
	if override.Enforcement != "" {
		base.Enforcement = override.Enforcement
	}
	if len(override.IncludeRefs) > 0 {
		base.IncludeRefs = override.IncludeRefs
	}
	if override.Rules.PullRequest != nil {
		base.Rules.PullRequest = override.Rules.PullRequest
	}
	if override.Rules.RequiredStatusChecks != nil {
		base.Rules.RequiredStatusChecks = override.Rules.RequiredStatusChecks
	}
	base.bypassPolicy = mergeBypassPolicy(base.bypassPolicy, override.bypassPolicy)
	return base
}

// mergeRepositoryPolicy overlays non-nil repository settings from override onto base.
func mergeRepositoryPolicy(base, override repositoryPolicy) repositoryPolicy {
	if override.DefaultBranch != "" {
		base.DefaultBranch = override.DefaultBranch
	}
	if override.Visibility != nil {
		base.Visibility = override.Visibility
	}
	if override.Features.HasWiki != nil {
		base.Features.HasWiki = override.Features.HasWiki
	}
	if override.Features.HasIssues != nil {
		base.Features.HasIssues = override.Features.HasIssues
	}
	if override.Features.HasProjects != nil {
		base.Features.HasProjects = override.Features.HasProjects
	}
	if override.Features.HasDiscussions != nil {
		base.Features.HasDiscussions = override.Features.HasDiscussions
	}
	if override.Releases.Immutable != nil {
		base.Releases.Immutable = override.Releases.Immutable
	}
	if override.PullRequests.CreationPolicy != nil {
		base.PullRequests.CreationPolicy = override.PullRequests.CreationPolicy
	}
	if override.PullRequests.AllowMergeCommit != nil {
		base.PullRequests.AllowMergeCommit = override.PullRequests.AllowMergeCommit
	}
	if override.PullRequests.AllowSquashMerge != nil {
		base.PullRequests.AllowSquashMerge = override.PullRequests.AllowSquashMerge
	}
	if override.PullRequests.AllowRebaseMerge != nil {
		base.PullRequests.AllowRebaseMerge = override.PullRequests.AllowRebaseMerge
	}
	if override.PullRequests.AllowAutoMerge != nil {
		base.PullRequests.AllowAutoMerge = override.PullRequests.AllowAutoMerge
	}
	if override.PullRequests.DeleteBranchOnMerge != nil {
		base.PullRequests.DeleteBranchOnMerge = override.PullRequests.DeleteBranchOnMerge
	}
	if override.PullRequests.AllowUpdateBranch != nil {
		base.PullRequests.AllowUpdateBranch = override.PullRequests.AllowUpdateBranch
	}
	if override.PullRequests.MergeCommitTitle != nil {
		base.PullRequests.MergeCommitTitle = override.PullRequests.MergeCommitTitle
	}
	if override.PullRequests.MergeCommitMessage != nil {
		base.PullRequests.MergeCommitMessage = override.PullRequests.MergeCommitMessage
	}
	if override.PullRequests.SquashMergeCommitTitle != nil {
		base.PullRequests.SquashMergeCommitTitle = override.PullRequests.SquashMergeCommitTitle
	}
	if override.PullRequests.SquashMergeCommitMessage != nil {
		base.PullRequests.SquashMergeCommitMessage = override.PullRequests.SquashMergeCommitMessage
	}
	if override.Commits.WebCommitSignoffRequired != nil {
		base.Commits.WebCommitSignoffRequired = override.Commits.WebCommitSignoffRequired
	}
	if override.Actions.DefaultWorkflowPermissions != nil {
		base.Actions.DefaultWorkflowPermissions = override.Actions.DefaultWorkflowPermissions
	}
	if override.Actions.CanApprovePullRequestReviews != nil {
		base.Actions.CanApprovePullRequestReviews = override.Actions.CanApprovePullRequestReviews
	}
	if override.Actions.SHAPinningRequired != nil {
		base.Actions.SHAPinningRequired = override.Actions.SHAPinningRequired
	}
	if override.Actions.ForkPRApprovalPolicy != nil {
		base.Actions.ForkPRApprovalPolicy = override.Actions.ForkPRApprovalPolicy
	}
	if override.Actions.SelfHostedRunners != nil {
		base.Actions.SelfHostedRunners = override.Actions.SelfHostedRunners
	}
	if override.Security.DependabotAlerts != nil {
		base.Security.DependabotAlerts = override.Security.DependabotAlerts
	}
	if override.Security.DependabotSecurityUpdates != nil {
		base.Security.DependabotSecurityUpdates = override.Security.DependabotSecurityUpdates
	}
	if override.Security.SecretScanning != nil {
		base.Security.SecretScanning = override.Security.SecretScanning
	}
	if override.Security.SecretScanningPushProtection != nil {
		base.Security.SecretScanningPushProtection = override.Security.SecretScanningPushProtection
	}
	if override.Security.PrivateVulnerabilityReporting != nil {
		base.Security.PrivateVulnerabilityReporting = override.Security.PrivateVulnerabilityReporting
	}
	if override.Security.CodeScanningDefaultSetup != nil {
		base.Security.CodeScanningDefaultSetup = override.Security.CodeScanningDefaultSetup
	}
	if override.CodeOwners.Required != nil {
		base.CodeOwners.Required = override.CodeOwners.Required
	}
	if override.CodeOwners.DefaultOwner != "" {
		base.CodeOwners.DefaultOwner = override.CodeOwners.DefaultOwner
	}
	return base
}

// auditRepo fetches repository metadata and rulesets, then returns policy violations for one repository.
func auditRepo(repo string, pol repoPolicy, teams map[string]string, userIDs map[string]int64) ([]string, error) {
	info, err := ghJSON[repoInfo]("/repos/" + repo)
	if err != nil {
		return nil, err
	}
	var issues []string
	if info.Archived {
		issues = append(issues, "repository is archived")
	}
	if info.Disabled {
		issues = append(issues, "repository is disabled")
	}
	if info.DefaultBranch != pol.DesiredDefaultBranch {
		issues = append(issues, fmt.Sprintf("default branch is %q, want %q", info.DefaultBranch, pol.DesiredDefaultBranch))
	}
	if pol.Repository != nil {
		issues = append(issues, auditRepositorySettings(repo, info, *pol.Repository, teams)...)
	}
	rulesets, err := ghJSON[[]ruleset]("/repos/" + repo + "/rulesets?includes_parents=true")
	if err != nil {
		if isRulesetsUnavailable(err) {
			issues = append(issues, "repository rulesets are unavailable for this repository or plan")
			return issues, nil
		}
		return nil, err
	}
	for i := range rulesets {
		if rulesets[i].ID != 0 {
			detail, err := ghJSON[ruleset](fmt.Sprintf("/repos/%s/rulesets/%d", repo, rulesets[i].ID))
			if err != nil {
				return nil, err
			}
			rulesets[i] = detail
		}
	}

	issues = append(issues, auditProtection(rulesets, info.DefaultBranch, pol.Protection, userIDs)...)
	if pol.Ruleset.Required != nil && !*pol.Ruleset.Required {
		return issues, nil
	}

	// Report the closest matching workflow ruleset's issues.
	bestIssues := []string{"no matching active branch ruleset protects the default branch"}
	var best ruleset
	matched := false
	for _, rs := range rulesets {
		if rs.Target != pol.Ruleset.Target || (pol.Ruleset.Name != "" && rs.Name != pol.Ruleset.Name) {
			continue
		}
		rsIssues := auditRuleset(rs, info.DefaultBranch, *pol.Ruleset)
		rsIssues = append(rsIssues, auditBypass(rs, pol.Ruleset.bypassPolicy, userIDs)...)
		if !matched || len(rsIssues) < len(bestIssues) {
			bestIssues, best, matched = rsIssues, rs, true
		}
	}
	issues = append(issues, bestIssues...)
	if matched && pol.Ruleset.Rules.RequiredStatusChecks != nil {
		issues = append(issues, auditWorkflowChecks(repo, info.DefaultBranch, best)...)
	}
	return issues, nil
}

// Rulesets stack. Check every applicable restriction, not just the closest
// match: an additional no-bypass deletion rule would lock out the owner.
func auditProtection(rulesets []ruleset, branch string, pol refProtection, userIDs map[string]int64) []string {
	owner := bypassPolicy{Users: []string{pol.Owner}}
	var issues []string
	want := map[string]struct {
		name   string
		actors bypassPolicy
	}{
		"branch/required_signatures": {"main-sign", pol.Signing},
		"branch/deletion":            {"main-protect", owner},
		"branch/non_fast_forward":    {"main-protect", owner},
		"tag/deletion":               {"tag-protect", owner},
		"tag/creation":               {"tag-push", mergeBypassPolicy(owner, pol.TagPush)},
		"tag/update":                 {"tag-protect", owner},
	}
	found := map[string]bool{}
	for _, rs := range rulesets {
		refs := rs.Conditions.RefName
		if rs.Enforcement != "active" || len(refs.Exclude) != 0 {
			continue
		}
		if rs.Target == "branch" && !includesDefaultBranch(refs.Include, branch, []string{"~DEFAULT_BRANCH"}) {
			continue
		}
		if rs.Target == "tag" && !slices.Contains(refs.Include, "~ALL") {
			continue
		}
		for _, rule := range rs.Rules {
			key := rs.Target + "/" + rule.Type
			if expected, ok := want[key]; ok {
				if rs.Name == expected.name {
					found[key] = true
				}
				for _, issue := range auditBypass(rs, expected.actors, userIDs) {
					issues = append(issues, key+": "+issue)
				}
			}
		}
	}
	for key := range want {
		if !found[key] {
			issues = append(issues, "missing active protection: "+want[key].name+" "+key)
		}
	}
	slices.Sort(issues)
	return issues
}

// An omitted actor list can mean insufficient permissions, not zero actors.
func auditBypass(rs ruleset, pol bypassPolicy, userIDs map[string]int64) []string {
	if rs.BypassActors == nil {
		return []string{rs.Name + ": cannot inspect bypass actors"}
	}
	type actor struct {
		kind string
		id   int64
	}
	allowed := map[actor]string{}
	for _, login := range pol.Users {
		allowed[actor{"User", userIDs[login]}] = login
	}
	for _, id := range pol.Apps {
		allowed[actor{"Integration", id}] = fmt.Sprintf("app %d", id)
	}
	if pol.DeployKeys {
		allowed[actor{"DeployKey", 0}] = "deploy keys"
	}
	want := slices.Sorted(maps.Values(allowed))
	if len(want) == 0 && len(rs.BypassActors) != 0 {
		return []string{rs.Name + ": no bypass actors permitted"}
	}
	got := map[actor]bool{}
	var issues []string
	for _, a := range rs.BypassActors {
		key := actor{kind: a.ActorType}
		if a.ActorID != nil && a.ActorType != "DeployKey" {
			key.id = *a.ActorID
		}
		got[key] = a.Mode == "always"
		if _, ok := allowed[key]; !ok {
			who := a.ActorType
			if a.ActorID != nil {
				who = fmt.Sprintf("%s %d", who, *a.ActorID)
			}
			issues = append(issues, fmt.Sprintf("%s: lets %s bypass it, want only %s", rs.Name, who, strings.Join(want, ", ")))
		}
	}
	for key, name := range allowed {
		if !got[key] {
			issues = append(issues, fmt.Sprintf("%s: doesn't let %s bypass it directly", rs.Name, name))
		}
	}
	slices.Sort(issues)
	return issues
}

// lookupUserIDs returns the GitHub user ID for each login, which rulesets use for bypass actors.
func lookupUserIDs(logins []string) (map[string]int64, error) {
	ids := map[string]int64{}
	for _, login := range logins {
		if _, ok := ids[login]; ok {
			continue
		}
		user, err := ghJSON[struct {
			ID int64 `json:"id"`
		}]("/users/" + login)
		if err != nil {
			return nil, err
		}
		ids[login] = user.ID
	}
	return ids, nil
}

// auditOrg checks organization-level GitHub App installation and repository access requirements.
func auditOrg(org string, repos []string, pol organizationPolicy, teamMembers map[string][]string) ([]string, error) {
	var issues []string
	appIssues, err := auditOrgApp(org, pol)
	if err != nil {
		return nil, err
	}
	issues = append(issues, appIssues...)
	teamIssues, err := auditOrgTeams(org, pol.Teams, teamMembers)
	if err != nil {
		return nil, err
	}
	issues = append(issues, teamIssues...)
	accessIssues, err := auditOrgRepositoryAccess(repos, pol.RepositoryAccess)
	if err != nil {
		return nil, err
	}
	issues = append(issues, accessIssues...)
	return issues, nil
}

// auditOrgTeams checks the org has each team in teams, with exactly the members contributors.json
// lists for it, or invitations pending for them.
func auditOrgTeams(org string, teams map[string]string, teamMembers map[string][]string) ([]string, error) {
	var issues []string
	for _, key := range slices.Sorted(maps.Keys(teams)) {
		name := teams[key]
		slug := teamSlug(name)
		if _, found, err := ghJSONOptional[json.RawMessage]("/orgs/" + org + "/teams/" + slug); err != nil {
			return nil, err
		} else if !found {
			issues = append(issues, fmt.Sprintf("missing team %q", name))
			continue
		}
		members, err := ghJSON[[]teamMember]("/orgs/" + org + "/teams/" + slug + "/members?per_page=100")
		if err != nil {
			return nil, err
		}
		// Count pending invitations as members, so inviting someone is enough
		// until the invitation expires
		invited, err := ghJSON[[]teamMember]("/orgs/" + org + "/teams/" + slug + "/invitations?per_page=100")
		if err != nil {
			return nil, err
		}
		got := map[string]bool{}
		for _, m := range append(members, invited...) {
			got[strings.ToLower(m.Login)] = true
		}
		want := map[string]bool{}
		for _, login := range teamMembers[key] {
			want[login] = true
			if !got[login] {
				issues = append(issues, fmt.Sprintf("team %q is missing member %q", name, login))
			}
		}
		for _, m := range members {
			if !want[strings.ToLower(m.Login)] {
				issues = append(issues, fmt.Sprintf("team %q has member %q, who isn't in contributors.json for it", name, m.Login))
			}
		}
	}
	return issues, nil
}

// auditOrgApp checks organization-level GitHub App installation requirements.
func auditOrgApp(org string, pol organizationPolicy) ([]string, error) {
	if pol.DCOApp == nil || pol.DCOApp.Required == nil || !*pol.DCOApp.Required {
		return nil, nil
	}
	installations, err := ghJSON[orgInstallations]("/orgs/" + org + "/installations")
	if err != nil {
		return nil, err
	}
	for _, installation := range installations.Installations {
		slug := installation.AppSlug
		if slug == "" {
			slug = installation.App.Slug
		}
		if slug != pol.DCOApp.Slug {
			continue
		}
		if installation.RepositorySelection != pol.DCOApp.RepositorySelection {
			return []string{fmt.Sprintf("GitHub App %q repository_selection is %q, want %q", pol.DCOApp.Slug, installation.RepositorySelection, pol.DCOApp.RepositorySelection)}, nil
		}
		return nil, nil
	}
	return []string{fmt.Sprintf("GitHub App %q is not installed", pol.DCOApp.Slug)}, nil
}

// auditOrgRepositoryAccess checks each managed repository has only the policy-allowed direct access grants.
func auditOrgRepositoryAccess(repos []string, pol *repositoryAccessPolicy) ([]string, error) {
	if pol == nil {
		return nil, nil
	}
	wantTeams := map[string]teamAccessPolicy{}
	for _, team := range pol.Teams {
		wantTeams[team.Slug] = team
	}
	allowOtherTeams := pol.AllowOtherTeams != nil && *pol.AllowOtherTeams
	allowDirectCollaborators := pol.AllowDirectCollaborators != nil && *pol.AllowDirectCollaborators

	var issues []string
	for _, repo := range repos {
		teams, err := ghJSON[[]repoTeam]("/repos/" + repo + "/teams")
		if err != nil {
			return nil, err
		}
		gotTeams := map[string]repoTeam{}
		for _, team := range teams {
			gotTeams[team.Slug] = team
		}
		for slug, want := range wantTeams {
			got, ok := gotTeams[slug]
			if !ok {
				issues = append(issues, fmt.Sprintf("%s: missing team %q with %s access", repo, teamLabel(want), policyPermission(want.Permission)))
				continue
			}
			if got.Permission != want.Permission {
				issues = append(issues, fmt.Sprintf("%s: team %q has %s access, want %s", repo, teamLabel(want), policyPermission(got.Permission), policyPermission(want.Permission)))
			}
		}
		if !allowOtherTeams {
			for _, got := range teams {
				if _, ok := wantTeams[got.Slug]; ok {
					continue
				}
				issues = append(issues, fmt.Sprintf("%s: unexpected team %q has %s access", repo, got.Name, policyPermission(got.Permission)))
			}
		}
		if !allowDirectCollaborators {
			collaborators, err := ghJSON[[]repoCollaborator]("/repos/" + repo + "/collaborators?affiliation=direct")
			if err != nil {
				return nil, err
			}
			for _, collaborator := range collaborators {
				issues = append(issues, fmt.Sprintf("%s: unexpected direct collaborator %q", repo, collaborator.Login))
			}
		}
	}
	return issues, nil
}

// auditRepositorySettings compares repository metadata and ancillary endpoints against policy.
func auditRepositorySettings(repo string, info repoInfo, pol repositoryPolicy, teams map[string]string) []string {
	var issues []string
	issues = appendStringIssue(issues, "repository.visibility", info.Visibility, pol.Visibility)
	issues = appendBoolIssue(issues, "repository.features.has_wiki", info.HasWiki, pol.Features.HasWiki)
	issues = appendBoolIssue(issues, "repository.features.has_issues", info.HasIssues, pol.Features.HasIssues)
	issues = appendBoolIssue(issues, "repository.features.has_projects", info.HasProjects, pol.Features.HasProjects)
	issues = appendBoolIssue(issues, "repository.features.has_discussions", info.HasDiscussions, pol.Features.HasDiscussions)
	issues = appendStringIssue(issues, "repository.pull_requests.creation_policy", info.PullRequestCreationPolicy, pol.PullRequests.CreationPolicy)
	issues = appendBoolIssue(issues, "repository.pull_requests.allow_merge_commit", info.AllowMergeCommit, pol.PullRequests.AllowMergeCommit)
	issues = appendBoolIssue(issues, "repository.pull_requests.allow_squash_merge", info.AllowSquashMerge, pol.PullRequests.AllowSquashMerge)
	issues = appendBoolIssue(issues, "repository.pull_requests.allow_rebase_merge", info.AllowRebaseMerge, pol.PullRequests.AllowRebaseMerge)
	issues = appendBoolIssue(issues, "repository.pull_requests.allow_auto_merge", info.AllowAutoMerge, pol.PullRequests.AllowAutoMerge)
	issues = appendBoolIssue(issues, "repository.pull_requests.delete_branch_on_merge", info.DeleteBranchOnMerge, pol.PullRequests.DeleteBranchOnMerge)
	issues = appendBoolIssue(issues, "repository.pull_requests.allow_update_branch", info.AllowUpdateBranch, pol.PullRequests.AllowUpdateBranch)
	issues = appendStringIssue(issues, "repository.pull_requests.merge_commit_title", info.MergeCommitTitle, pol.PullRequests.MergeCommitTitle)
	issues = appendStringIssue(issues, "repository.pull_requests.merge_commit_message", info.MergeCommitMessage, pol.PullRequests.MergeCommitMessage)
	issues = appendStringIssue(issues, "repository.pull_requests.squash_merge_commit_title", info.SquashMergeCommitTitle, pol.PullRequests.SquashMergeCommitTitle)
	issues = appendStringIssue(issues, "repository.pull_requests.squash_merge_commit_message", info.SquashMergeCommitMessage, pol.PullRequests.SquashMergeCommitMessage)
	issues = appendBoolIssue(issues, "repository.commits.web_commit_signoff_required", info.WebCommitSignoffRequired, pol.Commits.WebCommitSignoffRequired)
	if pol.Releases.Immutable != nil {
		immutable, err := immutableReleasesEnabled(repo)
		if err != nil {
			issues = append(issues, "repository.releases.immutable: "+err.Error())
		} else {
			issues = appendBoolIssue(issues, "repository.releases.immutable", immutable, pol.Releases.Immutable)
		}
	}
	issues = append(issues, auditActions(repo, pol.Actions)...)
	issues = append(issues, auditSecurity(repo, info, pol.Security)...)
	issues = append(issues, auditCodeOwners(repo, pol.CodeOwners, teams)...)
	return issues
}

// auditActions compares the repository's effective GitHub Actions settings, which include any
// organization policy, against policy.
func auditActions(repo string, pol actionsPolicy) []string {
	var issues []string
	if pol.SHAPinningRequired != nil {
		perms, err := ghJSON[actionsPermissions]("/repos/" + repo + "/actions/permissions")
		if err != nil {
			issues = append(issues, "repository.actions.sha_pinning_required: "+err.Error())
		} else {
			issues = appendBoolIssue(issues, "repository.actions.sha_pinning_required", perms.SHAPinningRequired, pol.SHAPinningRequired)
		}
	}
	if pol.DefaultWorkflowPermissions != nil || pol.CanApprovePullRequestReviews != nil {
		perms, err := ghJSON[workflowPermissions]("/repos/" + repo + "/actions/permissions/workflow")
		if err != nil {
			issues = append(issues, "repository.actions workflow permissions: "+err.Error())
		} else {
			issues = appendStringIssue(issues, "repository.actions.default_workflow_permissions", perms.DefaultWorkflowPermissions, pol.DefaultWorkflowPermissions)
			issues = appendBoolIssue(issues, "repository.actions.can_approve_pull_request_reviews", perms.CanApprovePullRequestReviews, pol.CanApprovePullRequestReviews)
		}
	}
	if pol.ForkPRApprovalPolicy != nil {
		approval, err := ghJSON[forkPRApproval]("/repos/" + repo + "/actions/permissions/fork-pr-contributor-approval")
		if err != nil {
			issues = append(issues, "repository.actions.fork_pr_approval_policy: "+err.Error())
		} else {
			issues = appendStringIssue(issues, "repository.actions.fork_pr_approval_policy", approval.ApprovalPolicy, pol.ForkPRApprovalPolicy)
		}
	}
	if pol.SelfHostedRunners != nil {
		list, err := ghJSON[runners]("/repos/" + repo + "/actions/runners")
		if err != nil {
			issues = append(issues, "repository.actions.self_hosted_runners: "+err.Error())
		} else {
			issues = appendBoolIssue(issues, "repository.actions.self_hosted_runners", list.TotalCount > 0, pol.SelfHostedRunners)
		}
	}
	return issues
}

// auditSecurity compares the repository's security features against policy.
func auditSecurity(repo string, info repoInfo, pol securityPolicy) []string {
	var issues []string
	if pol.DependabotAlerts != nil {
		enabled, err := ghExists("/repos/" + repo + "/vulnerability-alerts")
		if err != nil {
			issues = append(issues, "repository.security.dependabot_alerts: "+err.Error())
		} else {
			issues = appendBoolIssue(issues, "repository.security.dependabot_alerts", enabled, pol.DependabotAlerts)
		}
	}
	if pol.DependabotSecurityUpdates != nil || pol.SecretScanning != nil || pol.SecretScanningPushProtection != nil {
		if sa := info.SecurityAndAnalysis; sa == nil {
			issues = append(issues, "repository.security: security_and_analysis is unavailable; it needs admin access to the repository")
		} else {
			issues = appendBoolIssue(issues, "repository.security.dependabot_security_updates", sa.DependabotSecurityUpdates.enabled(), pol.DependabotSecurityUpdates)
			issues = appendBoolIssue(issues, "repository.security.secret_scanning", sa.SecretScanning.enabled(), pol.SecretScanning)
			issues = appendBoolIssue(issues, "repository.security.secret_scanning_push_protection", sa.SecretScanningPushProtection.enabled(), pol.SecretScanningPushProtection)
		}
	}
	if pol.PrivateVulnerabilityReporting != nil {
		reporting, err := ghJSON[enabledSetting]("/repos/" + repo + "/private-vulnerability-reporting")
		if err != nil {
			issues = append(issues, "repository.security.private_vulnerability_reporting: "+err.Error())
		} else {
			issues = appendBoolIssue(issues, "repository.security.private_vulnerability_reporting", reporting.Enabled, pol.PrivateVulnerabilityReporting)
		}
	}
	if pol.CodeScanningDefaultSetup != nil {
		setup, err := ghJSON[codeScanningDefaultSetup]("/repos/" + repo + "/code-scanning/default-setup")
		if err != nil {
			issues = append(issues, "repository.security.code_scanning_default_setup: "+err.Error())
		} else {
			issues = appendBoolIssue(issues, "repository.security.code_scanning_default_setup", setup.State == "configured", pol.CodeScanningDefaultSetup)
		}
	}
	return issues
}

// auditCodeOwners checks the repository has a CODEOWNERS file that GitHub can apply. GitHub
// ignores owners it can't resolve, such as teams without write access.
func auditCodeOwners(repo string, pol codeOwnersPolicy, teams map[string]string) []string {
	if pol.Required == nil || !*pol.Required {
		return nil
	}
	result, found, err := ghJSONOptional[codeOwnersErrors]("/repos/" + repo + "/codeowners/errors")
	if err != nil {
		return []string{"repository.codeowners: " + err.Error()}
	}
	if !found {
		return []string{"repository.codeowners: no CODEOWNERS file"}
	}
	var issues []string
	for _, e := range result.Errors {
		issues = append(issues, fmt.Sprintf("repository.codeowners: line %d: %s", e.Line, e.Kind))
	}
	if pol.DefaultOwner == "" {
		return issues
	}
	name, ok := teams[pol.DefaultOwner]
	if !ok {
		return append(issues, fmt.Sprintf("repository.codeowners.default_owner %q isn't in organizations.teams", pol.DefaultOwner))
	}
	org, _, _ := strings.Cut(repo, "/")
	owner := "@" + org + "/" + teamSlug(name)
	file, found, err := ghJSONOptional[struct {
		Content string `json:"content"`
	}]("/repos/" + repo + "/contents/.github/CODEOWNERS")
	if err != nil {
		return append(issues, "repository.codeowners: "+err.Error())
	}
	if !found {
		return append(issues, "repository.codeowners: no .github/CODEOWNERS file")
	}
	data, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(file.Content, "\n", ""))
	if err != nil {
		return append(issues, "repository.codeowners: decode .github/CODEOWNERS: "+err.Error())
	}
	// GitHub applies the last matching rule, so every rule must include the
	// owner for it to approve every change
	hasDefault := false
	for i, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		if fields[0] == "*" {
			hasDefault = true
		}
		if !slices.ContainsFunc(fields[1:], func(f string) bool { return strings.EqualFold(f, owner) }) {
			issues = append(issues, fmt.Sprintf("repository.codeowners: line %d (%s) isn't owned by %s", i+1, fields[0], owner))
		}
	}
	if !hasDefault {
		issues = append(issues, fmt.Sprintf("repository.codeowners: no * rule owned by %s", owner))
	}
	return issues
}

// auditRuleset compares a GitHub ruleset against the desired branch ruleset policy.
func auditRuleset(rs ruleset, defaultBranch string, pol rulesetPolicy) []string {
	var issues []string
	label := rs.Name
	if label == "" {
		label = fmt.Sprintf("ruleset %d", rs.ID)
	}
	if pol.Name != "" && rs.Name != pol.Name {
		issues = append(issues, fmt.Sprintf("%s: name is %q, want %q", label, rs.Name, pol.Name))
	}
	if rs.Target != pol.Target {
		issues = append(issues, fmt.Sprintf("%s: target is %q, want %q", label, rs.Target, pol.Target))
	}
	if rs.Enforcement != pol.Enforcement {
		issues = append(issues, fmt.Sprintf("%s: enforcement is %q, want %q", label, rs.Enforcement, pol.Enforcement))
	}
	if !includesDefaultBranch(rs.Conditions.RefName.Include, defaultBranch, pol.IncludeRefs) {
		issues = append(issues, fmt.Sprintf("%s: does not include the default branch", label))
	}
	if excludesDefaultBranch(rs.Conditions.RefName.Exclude, defaultBranch) {
		issues = append(issues, fmt.Sprintf("%s: excludes the default branch", label))
	}

	rules := map[string]rule{}
	for _, r := range rs.Rules {
		rules[r.Type] = r
	}
	if pol.Rules.PullRequest != nil {
		pr, ok := rules["pull_request"]
		if !ok {
			issues = append(issues, fmt.Sprintf("%s: missing pull_request rule", label))
		} else {
			issues = append(issues, auditPullRequestRule(label, pr.Parameters, *pol.Rules.PullRequest)...)
		}
	}
	if pol.Rules.RequiredStatusChecks != nil {
		rsc, ok := rules["required_status_checks"]
		if pol.Rules.RequiredStatusChecks.Required && !ok {
			issues = append(issues, fmt.Sprintf("%s: missing required_status_checks rule", label))
		} else if ok {
			issues = append(issues, auditRequiredStatusChecksRule(label, rsc.Parameters, *pol.Rules.RequiredStatusChecks)...)
		}
	}
	return issues
}

// auditPullRequestRule compares pull request rule parameters against policy expectations.
func auditPullRequestRule(label string, params map[string]any, pol pullRequestPolicy) []string {
	checks := []struct {
		name string
		want any
	}{
		{"required_approving_review_count", float64(pol.RequiredApprovingReviewCount)},
		{"dismiss_stale_reviews_on_push", pol.DismissStaleReviewsOnPush},
		{"require_code_owner_review", pol.RequireCodeOwnerReview},
		{"require_last_push_approval", pol.RequireLastPushApproval},
		{"require_extra_approval_for_unattributed_changes", pol.RequireExtraApprovalForUnattributedChanges},
	}
	var issues []string
	for _, check := range checks {
		got, ok := params[check.name]
		if !ok || got != check.want {
			issues = append(issues, fmt.Sprintf("%s: pull_request.%s is %v, want %v", label, check.name, got, check.want))
		}
	}
	if pol.AllowedMergeMethods != nil {
		var got []string
		raw, _ := params["allowed_merge_methods"].([]any)
		for _, m := range raw {
			if s, ok := m.(string); ok {
				got = append(got, s)
			}
		}
		slices.Sort(got)
		want := slices.Sorted(slices.Values(pol.AllowedMergeMethods))
		if !slices.Equal(got, want) {
			issues = append(issues, fmt.Sprintf("%s: pull_request.allowed_merge_methods is %v, want %v", label, got, want))
		}
	}
	return issues
}

// auditRequiredStatusChecksRule verifies that all policy-required status checks are present.
func auditRequiredStatusChecksRule(label string, params map[string]any, pol requiredStatusChecksPolicy) []string {
	if len(pol.Checks) == 0 {
		return nil
	}
	actual := map[string]bool{}
	if raw, ok := params["required_status_checks"].([]any); ok {
		for _, item := range raw {
			switch v := item.(type) {
			case string:
				actual[v] = true
			case map[string]any:
				if context, ok := v["context"].(string); ok {
					actual[context] = true
				}
			}
		}
	}
	var issues []string
	for _, want := range pol.Checks {
		if !actual[want] {
			issues = append(issues, fmt.Sprintf("%s: missing required status check %q", label, want))
		}
	}
	return issues
}

// actionsAppID is the GitHub Actions app, which reports workflow jobs as checks.
const actionsAppID = 15368

// workflowFile is the part of a workflow file that decides which checks it reports.
type workflowFile struct {
	On   any                    `yaml:"on"`
	Jobs map[string]workflowJob `yaml:"jobs"`
}

type workflowJob struct {
	Name     string `yaml:"name"`
	Uses     string `yaml:"uses"`
	Strategy struct {
		Matrix any `yaml:"matrix"`
	} `yaml:"strategy"`
}

// prCheck is a check that a workflow job reports on pull requests to the default branch.
type prCheck struct {
	name string
	file string
	// expanded is set for matrix jobs and reusable workflow calls, whose checks are
	// named "<name> (<matrix values>)" or "<name> / <called job>"
	expanded bool
	// filtered is set when path filters can stop the workflow running, so the check
	// never reports and a pull request requiring it waits forever
	filtered bool
}

func (c prCheck) reports(check string) bool {
	if check == c.name {
		return true
	}
	return c.expanded && (strings.HasPrefix(check, c.name+" (") || strings.HasPrefix(check, c.name+" / "))
}

// auditWorkflowChecks compares the ruleset's required checks with the jobs that run on pull requests
// to the default branch. It reports required checks no job reports, required checks that path filters
// can stop reporting, and pull request jobs that aren't required.
func auditWorkflowChecks(repo, defaultBranch string, rs ruleset) []string {
	label := rs.Name
	if label == "" {
		label = fmt.Sprintf("ruleset %d", rs.ID)
	}
	checks, err := pullRequestChecks(repo, defaultBranch)
	if err != nil {
		return []string{fmt.Sprintf("%s: workflows: %v", label, err)}
	}
	required := requiredActionsChecks(rs)
	var issues []string
	for _, name := range required {
		i := slices.IndexFunc(checks, func(c prCheck) bool { return c.reports(name) })
		switch {
		case i < 0:
			issues = append(issues, fmt.Sprintf("%s: required check %q isn't reported by any pull request job", label, name))
		case checks[i].filtered:
			issues = append(issues, fmt.Sprintf("%s: required check %q comes from %s, whose path filters can stop it reporting", label, name, checks[i].file))
		}
	}
	for _, c := range checks {
		if !c.filtered && !slices.ContainsFunc(required, c.reports) {
			issues = append(issues, fmt.Sprintf("%s: pull request job %q in %s isn't a required check", label, c.name, c.file))
		}
	}
	return issues
}

// requiredActionsChecks returns the ruleset's required checks that GitHub Actions could report,
// leaving out checks from other apps, such as DCO.
func requiredActionsChecks(rs ruleset) []string {
	var checks []string
	for _, r := range rs.Rules {
		if r.Type != "required_status_checks" {
			continue
		}
		raw, _ := r.Parameters["required_status_checks"].([]any)
		for _, item := range raw {
			v, _ := item.(map[string]any)
			name, _ := v["context"].(string)
			if app, ok := v["integration_id"].(float64); ok && app != actionsAppID {
				continue
			}
			if name != "" {
				checks = append(checks, name)
			}
		}
	}
	return checks
}

// pullRequestChecks reads the workflows on ref and returns the checks their jobs report on pull
// requests to ref.
func pullRequestChecks(repo, ref string) ([]prCheck, error) {
	files, found, err := ghJSONOptional[[]struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}]("/repos/" + repo + "/contents/.github/workflows?ref=" + ref)
	if err != nil || !found {
		return nil, err
	}
	var checks []prCheck
	for _, f := range files {
		if !strings.HasSuffix(f.Name, ".yml") && !strings.HasSuffix(f.Name, ".yaml") {
			continue
		}
		file, err := ghJSON[struct {
			Content string `json:"content"`
		}]("/repos/" + repo + "/contents/" + f.Path + "?ref=" + ref)
		if err != nil {
			return nil, err
		}
		data, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(file.Content, "\n", ""))
		if err != nil {
			return nil, fmt.Errorf("decode %s: %w", f.Name, err)
		}
		var wf workflowFile
		if err := yaml.Unmarshal(data, &wf); err != nil {
			return nil, fmt.Errorf("parse %s: %w", f.Name, err)
		}
		runs, filtered := wf.pullRequestTrigger(ref)
		if !runs {
			continue
		}
		for _, id := range slices.Sorted(maps.Keys(wf.Jobs)) {
			job := wf.Jobs[id]
			checks = append(checks, prCheck{
				name:     cmp.Or(job.Name, id),
				file:     f.Name,
				expanded: job.Strategy.Matrix != nil || job.Uses != "",
				filtered: filtered,
			})
		}
	}
	return checks, nil
}

// pullRequestTrigger reports whether the workflow runs on pull requests to branch, and whether
// path filters can stop it running.
func (wf workflowFile) pullRequestTrigger(branch string) (runs, filtered bool) {
	events := []string{"pull_request", "pull_request_target"}
	switch on := wf.On.(type) {
	case string:
		return slices.Contains(events, on), false
	case []any:
		return slices.ContainsFunc(on, func(e any) bool {
			s, _ := e.(string)
			return slices.Contains(events, s)
		}), false
	case map[string]any:
		for _, event := range events {
			v, ok := on[event]
			if !ok {
				continue
			}
			filter, _ := v.(map[string]any)
			if !branchFilterMatches(filter, branch) {
				continue
			}
			_, paths := filter["paths"]
			_, ignore := filter["paths-ignore"]
			return true, paths || ignore
		}
	}
	return false, false
}

// branchFilterMatches reports whether a pull request event's branches and branches-ignore
// filters let it run for pull requests to branch.
func branchFilterMatches(filter map[string]any, branch string) bool {
	matches := func(key string) bool {
		patterns, _ := filter[key].([]any)
		return slices.ContainsFunc(patterns, func(p any) bool {
			s, _ := p.(string)
			// Approximates GitHub's globs, where ** also matches /
			ok, _ := path.Match(strings.ReplaceAll(s, "**", "*"), branch)
			return ok
		})
	}
	if _, ok := filter["branches"]; ok {
		return matches("branches")
	}
	return !matches("branches-ignore")
}

// appendBoolIssue appends a standard mismatch message when a boolean policy is set and not met.
func appendBoolIssue(issues []string, name string, got bool, want *bool) []string {
	if want == nil || got == *want {
		return issues
	}
	return append(issues, fmt.Sprintf("%s is %t, want %t", name, got, *want))
}

// appendStringIssue appends a standard mismatch message when a string policy is set and not met.
func appendStringIssue(issues []string, name string, got string, want *string) []string {
	if want == nil || got == *want {
		return issues
	}
	return append(issues, fmt.Sprintf("%s is %q, want %q", name, got, *want))
}

// boolPtr returns a pointer to value for defaulted optional policy booleans.
func boolPtr(value bool) *bool {
	return &value
}

// teamSlug derives GitHub's default team slug from a display name.
func teamSlug(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	name = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(name, "-")
	return strings.Trim(name, "-")
}

// githubPermission normalizes human policy names to GitHub API permission names.
func githubPermission(permission string) string {
	switch permission {
	case "read":
		return "pull"
	case "write":
		return "push"
	default:
		return permission
	}
}

// policyPermission renders GitHub API permission names as human policy names.
func policyPermission(permission string) string {
	switch permission {
	case "pull":
		return "read"
	case "push":
		return "write"
	default:
		return permission
	}
}

// teamLabel returns a stable human-readable team label for audit messages.
func teamLabel(team teamAccessPolicy) string {
	if team.Name != "" {
		return team.Name
	}
	return team.Slug
}

// orgsFromRepos returns sorted unique GitHub organization names from owner/repo entries.
func orgsFromRepos(repos []string) []string {
	seen := map[string]bool{}
	for _, repo := range repos {
		owner, _, ok := strings.Cut(repo, "/")
		if ok && owner != "" {
			seen[owner] = true
		}
	}
	orgs := make([]string, 0, len(seen))
	for org := range seen {
		orgs = append(orgs, org)
	}
	sort.Strings(orgs)
	return orgs
}

// reposByOrg groups sorted owner/repo entries by GitHub organization.
func reposByOrg(repos []string) map[string][]string {
	groups := map[string][]string{}
	for _, repo := range repos {
		owner, _, ok := strings.Cut(repo, "/")
		if ok && owner != "" {
			groups[owner] = append(groups[owner], repo)
		}
	}
	return groups
}

// printResult prints one grouped audit result immediately after that subject is checked.
func printResult(status, subject string, messages []string) {
	fmt.Printf("%s %s %s\n", statusIcon(status), status, subject)
	if status == "OK" && len(messages) == 1 && messages[0] == "compliant" {
		return
	}
	for _, message := range messages {
		fmt.Printf("  - %s\n", message)
	}
}

// statusIcon returns the display icon for a grouped audit status.
func statusIcon(status string) string {
	switch status {
	case "OK":
		return "✅"
	case "FAIL", "ERR":
		return "❌"
	case "SKIP":
		return "⏭️"
	default:
		return "•"
	}
}

// immutableReleasesEnabled reports whether release immutability is enabled, treating GitHub's 404 as disabled.
func immutableReleasesEnabled(repo string) (bool, error) {
	value, found, err := ghJSONOptional[immutableReleases]("/repos/" + repo + "/immutable-releases")
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}
	return value.Enabled, nil
}

// isRulesetsUnavailable reports whether GitHub says repository rulesets are not available for this repository.
func isRulesetsUnavailable(err error) bool {
	text := err.Error()
	return strings.Contains(text, "HTTP 403") && strings.Contains(text, "Upgrade to GitHub Pro")
}

// includesDefaultBranch reports whether ruleset include patterns cover the repository default branch.
func includesDefaultBranch(includes []string, defaultBranch string, policyIncludes []string) bool {
	allowed := map[string]bool{}
	for _, ref := range policyIncludes {
		allowed[ref] = true
		if ref == "~DEFAULT_BRANCH" {
			allowed["refs/heads/"+defaultBranch] = true
			allowed[defaultBranch] = true
		}
	}
	for _, ref := range includes {
		if allowed[ref] || ref == "~ALL" || ref == "refs/heads/"+defaultBranch || ref == defaultBranch {
			return true
		}
	}
	return false
}

// excludesDefaultBranch reports whether ruleset exclude patterns remove the repository default branch.
func excludesDefaultBranch(excludes []string, defaultBranch string) bool {
	for _, ref := range excludes {
		if ref == "~DEFAULT_BRANCH" || ref == "refs/heads/"+defaultBranch || ref == defaultBranch || ref == "~ALL" {
			return true
		}
	}
	return false
}

// ghJSON calls a read-only GitHub API endpoint with gh and decodes its JSON response.
func ghJSON[T any](endpoint string) (T, error) {
	var zero T
	out, err := ghAPI("--paginate", endpoint)
	if err != nil {
		return zero, fmt.Errorf("gh api %s failed: %s", endpoint, strings.TrimSpace(string(out)))
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	var value T
	if err := dec.Decode(&value); err != nil {
		return zero, fmt.Errorf("decode gh api %s: %w", endpoint, err)
	}
	return value, nil
}

// ghJSONOptional calls a GitHub API endpoint where a 404 means the feature is disabled or absent.
func ghJSONOptional[T any](endpoint string) (T, bool, error) {
	var zero T
	out, err := ghAPI(endpoint)
	if err != nil {
		text := strings.TrimSpace(string(out))
		if strings.Contains(text, "HTTP 404") || strings.Contains(strings.ToLower(text), "not found") {
			return zero, false, nil
		}
		return zero, false, fmt.Errorf("gh api %s failed: %s", endpoint, text)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	var value T
	if err := dec.Decode(&value); err != nil {
		return zero, false, fmt.Errorf("decode gh api %s: %w", endpoint, err)
	}
	return value, true, nil
}

// ghAPI runs gh api with args, giving up after a minute so one stalled request can't hang the audit.
func ghAPI(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gh", append([]string{"api"}, args...)...).CombinedOutput()
	if ctx.Err() != nil {
		// Callers report out, so say why it's cut short
		out = append(out, " (timed out after a minute)"...)
	}
	return out, err
}

// ghExists calls a GitHub API endpoint that answers 204 when a feature is on and 404 when it's off.
func ghExists(endpoint string) (bool, error) {
	out, err := ghAPI("--silent", endpoint)
	if err == nil {
		return true, nil
	}
	text := strings.TrimSpace(string(out))
	if strings.Contains(text, "HTTP 404") {
		return false, nil
	}
	return false, fmt.Errorf("gh api %s failed: %s", endpoint, text)
}

// stripJSONComments removes line and block comments from JSONC while preserving string contents.
func stripJSONComments(data []byte) ([]byte, error) {
	var out bytes.Buffer
	inString := false
	escaped := false
	for i := 0; i < len(data); i++ {
		ch := data[i]
		if inString {
			out.WriteByte(ch)
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}
		if ch == '"' {
			inString = true
			out.WriteByte(ch)
			continue
		}
		if ch == '/' && i+1 < len(data) {
			next := data[i+1]
			if next == '/' {
				i += 2
				for i < len(data) && data[i] != '\n' {
					i++
				}
				if i < len(data) {
					out.WriteByte('\n')
				}
				continue
			}
			if next == '*' {
				i += 2
				closed := false
				for i+1 < len(data) {
					if data[i] == '*' && data[i+1] == '/' {
						closed = true
						i++
						break
					}
					if data[i] == '\n' {
						out.WriteByte('\n')
					}
					i++
				}
				if !closed {
					return nil, errors.New("unterminated block comment")
				}
				continue
			}
		}
		out.WriteByte(ch)
	}
	if inString {
		return nil, errors.New("unterminated string")
	}
	return out.Bytes(), nil
}
