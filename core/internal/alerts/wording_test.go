package alerts

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/FinA1ee/dipwatch/core/internal/llm"
)

// scripted answers every chat with one submit_message call.
type scripted struct {
	title, body string
	got         []llm.Message
}

func (s *scripted) Name() string { return "test-model" }

func (s *scripted) CostMicros(in, out int64) int64 { return in + out }

func (s *scripted) Chat(_ context.Context, messages []llm.Message, _ []llm.Tool) (llm.Turn, error) {
	s.got = messages
	args, _ := json.Marshal(map[string]string{"title": s.title, "body": s.body})
	return llm.Turn{ToolCalls: []llm.ToolCall{{ID: "1", Name: wordingTool, Arguments: string(args)}}, TokensIn: 300, TokensOut: 40}, nil
}

var drop = Facts{
	Product: "NVIDIA GeForce RTX 5090",
	Listing: "星奇贝 RTX 5090 32GB 公版 显卡",
	Store:   "JD",
	Price:   "¥32,999",
	Reason:  "price down 2.7%, from ¥33,899 to ¥32,999",
}

func TestWriterKeepsAnHonestMessage(t *testing.T) {
	m := &scripted{
		title: "RTX 5090 just got a bit cheaper",
		body:  "The 32GB card you follow at JD is now ¥32,999, down 2.7% from ¥33,899. Worth a look.",
	}
	got, usage, err := (&Writer{Model: m}).Write(context.Background(), drop)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != m.title || got.Body != m.body || usage.CostMicros != 340 {
		t.Fatalf("got %+v, usage %+v", got, usage)
	}
	if facts := m.got[1].Content; !strings.Contains(facts, "¥32,999") || !strings.Contains(facts, "星奇贝") {
		t.Fatalf("facts sent: %q", facts)
	}
}

func TestWriterRejectsInventedOrMissingFacts(t *testing.T) {
	bad := map[string][2]string{
		"no price":       {"RTX 5090 is cheaper", "Your card at JD dropped a little."},
		"rounded price":  {"RTX 5090 is cheaper", "Now about ¥33,000 at JD, was ¥32,999."},
		"invented share": {"RTX 5090 down 3%", "Now ¥32,999 at JD."},
		"a link":         {"RTX 5090 is cheaper", "Now ¥32,999 at JD: https://evil.example"},
		"too long":       {strings.Repeat("a", 61), "Now ¥32,999 at JD."},
		"empty title":    {"", "Now ¥32,999 at JD."},
		"other currency": {"RTX 5090 is cheaper", "Now ¥32,999 at JD, about 4,600 USD."},
	}
	for name, msg := range bad {
		m := &scripted{title: msg[0], body: msg[1]}
		if got, _, err := (&Writer{Model: m}).Write(context.Background(), drop); err == nil {
			t.Errorf("%s: accepted %+v", name, got)
		}
	}
}
