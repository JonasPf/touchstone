package redact

import "testing"

func TestRedact(t *testing.T) {
	r := New([]Secret{{"ANTHROPIC_API_KEY", "sk-ant-123456"}, {"SHORT", "ab"}, {"QUOTED", `a"b\c`}})
	got := r.String(`key sk-ant-123456 and ab and {"v":"a\"b\\c"}`)
	want := `key [REDACTED:ANTHROPIC_API_KEY] and ab and {"v":"[REDACTED:QUOTED]"}`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestLongerSecretWins(t *testing.T) {
	r := New([]Secret{{"A", "abcd"}, {"B", "abcdefgh"}})
	if got := r.String("abcdefgh abcd"); got != "[REDACTED:B] [REDACTED:A]" {
		t.Errorf("got %s", got)
	}
}

func TestLoginFileSecrets(t *testing.T) {
	data := []byte(`{"claudeAiOauth":{"accessToken":"sk-ant-oat01-aaaa","refreshToken":"sk-ant-ort01-bbbb","expiresAt":1,"subscriptionType":"max"},
		"openrouter":{"type":"api","key":"sk-or-v1-cccc"}}`)
	got := map[string]string{}
	for _, s := range LoginFileSecrets(data) {
		got[s.Name] = s.Value
	}
	if len(got) != 3 || got["accessToken"] != "sk-ant-oat01-aaaa" || got["refreshToken"] != "sk-ant-ort01-bbbb" || got["key"] != "sk-or-v1-cccc" {
		t.Errorf("got %v", got)
	}
}
