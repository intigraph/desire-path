package source

import "testing"

func TestFeedbackRejectsMissingOrUnknownFields(t *testing.T) {
	for _, raw := range []string{
		"{", "null", "{}",
		`{"tool_name":"x","category":"arbitrary"}`,
		`{"tool_name":" ","category":"access-request"}`,
		`{"tool_name":"x","category":"rejected-call"}`,
		`{"tool_name":"x","category":"rejected-call","error":" "}`,
		`{"tool_name":"x","category":9}`,
	} {
		if _, err := Get("feedback").Extract([]byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}

func TestRejectedCallReasonIsPreserved(t *testing.T) {
	f, err := Get("feedback").Extract([]byte(`{"tool_name":"x","category":"rejected-call","error":"policy refused: read-only"}`))
	if err != nil || f.Error != "policy refused: read-only" {
		t.Fatalf("%#v %v", f, err)
	}
}
