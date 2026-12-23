package agent

import (
	"slices"
	"strings"
	"testing"
	"time"

	"selfide/internal/agentcfg"
	"selfide/internal/claude"
	"selfide/internal/rules"
)

func TestOrchestratedSupervisor(t *testing.T) {
	md := claude.Mode{Label: "Code", HeavyModel: "opus", Supervisor: true, Skills: true, OpenCodeModel: "p/mid", OpenCodeLightModel: "p/light"}
	o := orchFor(md, backendClaude)
	if o == nil || !o.Tiers.CanEdit || !o.Tiers.Skills || !o.Mid.OpenCode || o.Light.Model != "p/light" {
		t.Fatalf("%+v", o)
	}
	if orchFor(claude.Mode{HeavyModel: "opus"}, backendClaude) != nil {
		t.Fatal("only a supervisor mode is orchestrated")
	}
	// The loop is the same for an OpenCode lead: the lead's sub-agent starts are denied through opencode's rules.
	if oc := orchFor(md, backendOpenCode); oc == nil {
		t.Fatal("an OpenCode lead must be orchestrated too")
	} else {
		ocOpts := claude.TurnOptions{Mode: md}
		oc.shapeLead(&ocOpts)
		if !slices.Contains(ocOpts.Mode.DisallowedTools, "Task") || !slices.Contains(ocOpts.Mode.DisallowedTools, "Agent") {
			t.Fatalf("opencode lead keeps sub-agent tools: %v", ocOpts.Mode.DisallowedTools)
		}
	}
	if !strings.Contains(rules.Default(rules.Speed).Text, "single response") || !strings.Contains(agentcfg.ReviewerPrompt, "8 tool calls") || !strings.Contains(agentcfg.SupervisorPrompt, "parallel \"readOnly\"") {
		t.Fatal("speed rules are missing")
	}
	// A Claude mid tier works too; Safe mode leaves the executors read-only.
	md2 := claude.Mode{HeavyModel: "opus", MidModel: "sonnet", Supervisor: true, SafeGuard: true}
	if o2 := orchFor(md2, backendClaude); o2 == nil || o2.Tiers.CanEdit || o2.Mid.OpenCode {
		t.Fatalf("%+v", o2)
	}
	if !strings.Contains(o.note(), "```json") && !strings.Contains(o.note(), "JSON") {
		t.Fatal("no plan instructions")
	}
	opts := claude.TurnOptions{Mode: md}
	o.shapeLead(&opts)
	args, _, err := claude.BuildArgs(opts.Mode, claude.ArgsContext{ModeGuard: opts.ModeGuard, ModeGuardHook: "x"})
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(args, " ")
	if opts.Mode.Supervisor || strings.Contains(all, "--agents") || strings.Contains(all, "opencode_run") {
		t.Fatalf("the lead must start no sub-agents: %s", all)
	}
	for _, d := range []string{"Task", "Agent"} {
		found := false
		for _, x := range opts.ModeGuard.Deny {
			found = found || x == d
		}
		if !found {
			t.Errorf("lead may use %s", d)
		}
	}
}

func TestSupervisorBriefDemandsDetail(t *testing.T) {
	o := &orchestration{}
	n := o.note()
	for _, want := range []string{"investigate yourself", "exact file paths", "Verification", "Report", "dependsOn"} {
		if !strings.Contains(n, want) {
			t.Errorf("the lead's instructions lack %q", want)
		}
	}
}

func TestLeadAnswersFromScoutsWhenReadsAreOff(t *testing.T) {
	md := claude.Mode{Label: "Analyze", HeavyModel: "opus", Supervisor: true, OpenCodeLightModel: "p/light", DisallowedTools: []string{"Edit", "Write"}}
	for _, backend := range []string{backendClaude, backendOpenCode} {
		o := orchFor(md, backend)
		o.noReads = true
		opts := claude.TurnOptions{Mode: md}
		o.shapeLead(&opts)
		for _, tool := range []string{"Read", "Grep", "Glob", "Bash"} {
			inGuard := slices.Contains(opts.ModeGuard.Deny, tool)
			inMode := slices.Contains(opts.Mode.DisallowedTools, tool)
			if !inGuard || (backend == backendOpenCode && !inMode) {
				t.Fatalf("%s: %s must be off for the lead (guard %v, opencode rules %v)", backend, tool, inGuard, inMode)
			}
		}
	}
}

func TestAgentFilesBindTheTeam(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	md := claude.Mode{ID: "code", HeavyModel: "opus", MidModel: "sonnet", LightModel: "haiku", Supervisor: true}
	o := orchFor(md, backendClaude).withAgents(md, "", []string{"executor", "reviewer", "utility"})
	if o == nil || o.Mid.Model != "sonnet" || !o.noScouts {
		t.Fatalf("code: executors on, scouts off by default: %+v", o)
	}
	if o.Mid.Binding.Effort != "medium" || o.Light.Binding.Effort != "low" || o.Light.Binding.Thinking {
		t.Fatalf("role efforts from the agent files: %+v %+v", o.Mid.Binding, o.Light.Binding)
	}
	deep := claude.Mode{ID: "deep", HeavyModel: "opus", MidModel: "sonnet", LightModel: "haiku", Supervisor: true, DisallowedTools: []string{"Edit", "Write"}, PermissionMode: "default"}
	o = orchFor(deep, backendClaude).withAgents(deep, "", []string{"scout", "reviewer"})
	if o == nil || o.noScouts || o.scout == nil || o.scout.Model != "haiku" || o.scout.Binding.Effort != "low" {
		t.Fatalf("deep: the scout runs on its own fast model: %+v", o)
	}
	if orchFor(md, backendClaude).withAgents(md, "", []string{}) != nil {
		t.Fatal("a lead without sub-agents must not be orchestrated")
	}
	ex := agentcfg.Default("executor")
	ex.ReasoningEffort = "none"
	_ = agentcfg.Save(ex)
	o = orchFor(md, backendClaude).withAgents(md, "", nil)
	if o == nil || o.Mid.Binding.Effort != "low" || o.Mid.Binding.Thinking {
		t.Fatalf("none effort turns thinking off: %+v", o)
	}
	ex = agentcfg.Default("executor")
	ex.Prompt, ex.Model, ex.ReasoningEffort = "CUSTOM EXEC RULES", "claude-sonnet-5-5", "high"
	_ = agentcfg.Save(ex)
	o = orchFor(md, backendClaude).withAgents(md, "", nil)
	if o == nil || o.prompt("executor") != "CUSTOM EXEC RULES" || o.Mid.Model != "claude-sonnet-5-5" || o.Mid.Binding.Effort != "high" {
		t.Fatalf("the executor runs as its file says: %+v", o.Mid)
	}
	if d, n := o.limits("scout"); d != 45*time.Second || n != 2000 {
		t.Fatal("scout limits", d, n)
	}
	sup := agentcfg.Default("supervisor")
	sup.Commands = []string{}
	_ = agentcfg.Save(sup)
	if orchFor(md, backendClaude).withAgents(md, "review", nil) != nil {
		t.Fatal("supervisor rules off for a command: no orchestration")
	}
}

func TestClipReport(t *testing.T) {
	if clipReport("short", 10) != "short" || clipReport("abc", 0) != "abc" {
		t.Fatal("short reports stay")
	}
	if r := clipReport(strings.Repeat("я", 50), 10); !strings.HasPrefix(r, strings.Repeat("я", 10)+"\n[report cut") {
		t.Fatal(r)
	}
}

func TestLeadAgentFixesTheTurn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for mode, lead := range map[string]string{"fast": "fast", "code": "code", "deep": "deep", "bug": "bug", "plan": "plan"} {
		if a, ok := agentcfg.LeadFor(mode, ""); !ok || a.ID != lead {
			t.Fatalf("mode %s → %v %v", mode, a.ID, ok)
		}
	}
	if _, ok := agentcfg.LeadFor("safe", ""); ok {
		t.Fatal("safe has no lead agent")
	}
	plan, _ := agentcfg.LeadFor("plan", "")
	md := applyLead(claude.Mode{ID: "plan", Supervisor: true, Routing: "auto", HeavyModel: "opus", Primary: "heavy"}, plan)
	if !md.Supervisor || md.Routing != "off" || modeEffort(md) != "high" {
		t.Fatalf("plan keeps scouts (read in parallel before the lead) at its own effort: %+v", md)
	}
	bug, _ := agentcfg.LeadFor("bug", "")
	if md := applyLead(claude.Mode{ID: "bug", Supervisor: true, HeavyModel: "opus", Primary: "heavy"}, bug); !md.Supervisor || modeEffort(md) != "medium" {
		t.Fatalf("bug may hand independent fixes to executors: %+v", md)
	}
	fast, _ := agentcfg.LeadFor("fast", "")
	fast.Model = "claude-haiku-5-5"
	md = applyLead(claude.Mode{ID: "fast", HeavyModel: "opus", MidModel: "sonnet", Primary: "mid"}, fast)
	if claude.SessionModel(md) != "claude-haiku-5-5" || modeEffort(md) != "low" {
		t.Fatalf("fast: the lead's model and minimal effort: %s %s", claude.SessionModel(md), modeEffort(md))
	}
}

// Live run: a model wrote "acceptance" as a checklist array; the plan must still reach the executors.
func TestParsePlanTolerant(t *testing.T) {
	text := "```json\n{\"summary\":\"s\",\"tasks\":[{\"id\":\"t1\",\"prompt\":\"Edit a.\\n```ts\\nx\\n```\",\"scope\":\"a.go\",\"acceptance\":[\"done\",\"tests pass\"]},{\"id\":\"t2\",\"prompt\":\"Edit b\",\"scope\":[\"b.go\"]}]}\n```"
	p, ok := parsePlan(text)
	if !ok || len(p.Tasks) != 2 || p.Tasks[0].Acceptance != "done; tests pass" || p.Tasks[0].Scope[0] != "a.go" {
		t.Fatalf("%v %+v", ok, p)
	}
	if _, ok := parsePlan("Plain answer {not a plan}."); ok {
		t.Fatal("a plain answer is not a plan")
	}
}
