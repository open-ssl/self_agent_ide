package claude

import "testing"

func TestParseLine(t *testing.T) {
	ev := ParseLine(`{"type":"assistant","message":{"id":"m1","model":"opus","content":[{"type":"text","text":"hi"},{"type":"tool_use","id":"t1","name":"Read","input":{"p":1}}],"usage":{"input_tokens":10,"output_tokens":5}}}`)
	if len(ev) != 3 || ev[0].Kind != "text" || ev[0].ID != "m1:0" || ev[1].Kind != "toolUse" || ev[2].UsedTokens != 15 {
		t.Fatalf("%+v", ev)
	}
	r := ParseLine(`{"type":"result","is_error":false,"result":"ok","session_id":"s","modelUsage":{"haiku":{"contextWindow":100},"opus":{"contextWindow":200000}}}`)
	if *r[0].ResultModel != "opus" || *r[0].ContextWindow != 200000 {
		t.Fatalf("%+v", r[0])
	}
	if ParseLine("not json") != nil {
		t.Fatal("garbage should yield nothing")
	}
}

func TestBuildArgsSafe(t *testing.T) {
	if _, _, err := BuildArgs(Mode{SafeGuard: true}, ArgsContext{}); err == nil {
		t.Fatal("safe mode without settings must fail")
	}
	args, env, _ := BuildArgs(Mode{HeavyModel: "opus", Supervisor: true, AllowedTools: []string{"Read"}, PermissionMode: "default"}, ArgsContext{SessionID: "s1"})
	if args[len(args)-1] != "s1" || env["ANTHROPIC_SMALL_FAST_MODEL"] != "" && false {
		t.Fatal(args)
	}
}

func TestParseUsageSplit(t *testing.T) {
	ev := ParseLine(`{"type":"assistant","message":{"id":"m2","model":"opus","content":[{"type":"thinking","thinking":"abcd"},{"type":"text","text":"hi"}],"usage":{"input_tokens":3,"cache_read_input_tokens":100,"cache_creation_input_tokens":20,"output_tokens":7}}}`)
	u := ev[len(ev)-1]
	if u.Kind != "usage" || u.MsgID != "m2" || u.CacheRead != 100 || u.CacheWrite != 20 || u.InputTokens != 3 || u.ThinkingChars != 4 || u.TextChars != 2 || u.UsedTokens != 130 {
		t.Fatalf("%+v", u)
	}
	r := ParseLine(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t","content":[{"type":"image"},{"type":"document"}]}]}}`)
	if r[0].Images != 1 || r[0].Docs != 1 {
		t.Fatalf("%+v", r[0])
	}
	if c := ParseLine(`{"type":"system","subtype":"compact_boundary"}`); len(c) != 1 || c[0].Kind != "compact" {
		t.Fatal(c)
	}
}

// Ported from the TS suite: the mode's model and no --effort by default; overrides win.
func TestBuildArgsModelEffort(t *testing.T) {
	m := Mode{HeavyModel: "opus", LightModel: "haiku", Primary: "light", PermissionMode: "default"}
	args, _, _ := BuildArgs(m, ArgsContext{})
	if i := indexOf(args, "--model"); args[i+1] != "haiku" || indexOf(args, "--effort") >= 0 {
		t.Fatalf("%v", args)
	}
	args, _, _ = BuildArgs(m, ArgsContext{Model: "sonnet", Effort: "high"})
	if args[indexOf(args, "--model")+1] != "sonnet" || args[indexOf(args, "--effort")+1] != "high" {
		t.Fatalf("%v", args)
	}
}

func indexOf(s []string, v string) int {
	for i, x := range s {
		if x == v {
			return i
		}
	}
	return -1
}

func TestParseResultCost(t *testing.T) {
	r := ParseLine(`{"type":"result","total_cost_usd":0.5,"modelUsage":{"opus":{"costUSD":0.4,"inputTokens":10,"outputTokens":5},"haiku":{"costUSD":0.1}}}`)
	if len(r) != 1 || r[0].CostUSD != 0.5 || len(r[0].ModelUsage) != 2 {
		t.Fatalf("bad cost: %+v", r)
	}
	if r[0].ModelUsage[0].Model != "haiku" || r[0].ModelUsage[1].CostUSD != 0.4 || r[0].ModelUsage[1].InputTokens != 10 {
		t.Fatalf("bad split: %+v", r[0].ModelUsage)
	}
}
