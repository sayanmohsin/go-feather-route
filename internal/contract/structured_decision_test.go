package contract

import (
	"strings"
	"testing"
)

func TestDecodeStructuredDecisionRequiresExplicitModeAndSchema(t *testing.T) {
	valid := `{"mode":"structured","model":"test-model","input":{"question":"ok?"},"schema":{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}},"additionalProperties":false}}`
	if _, err := DecodeStructuredDecisionRequest([]byte(valid)); err != nil {
		t.Fatalf("DecodeStructuredDecisionRequest() error = %v", err)
	}

	for _, body := range []string{
		`{"model":"test-model","input":{},"schema":{"type":"object"}}`,
		`{"mode":"native","model":"test-model","input":{},"schema":{"type":"object"}}`,
		`{"mode":"structured","model":"test-model","input":{},"schema":{"type":"object","$ref":"https://example.invalid/schema"}}`,
	} {
		if _, err := DecodeStructuredDecisionRequest([]byte(body)); err == nil {
			t.Errorf("DecodeStructuredDecisionRequest(%s) unexpectedly succeeded", body)
		}
	}
}

func TestValidateStructuredOutput(t *testing.T) {
	schema := []byte(`{"type":"object","required":["label"],"properties":{"label":{"type":"string","enum":["allow","deny"]}},"additionalProperties":false}`)
	if _, err := ValidateStructuredOutput(schema, []byte(`{"label":"allow"}`)); err != nil {
		t.Fatalf("valid output rejected: %v", err)
	}
	for _, output := range []string{`{"label":"maybe"}`, `{"label":false}`, `{"label":"allow","unexpected":true}`, `not-json`} {
		if _, err := ValidateStructuredOutput(schema, []byte(output)); err == nil {
			t.Errorf("ValidateStructuredOutput(%q) unexpectedly succeeded", output)
		}
	}
}

func TestDecodeStructuredDecisionRejectsInvalidSchema(t *testing.T) {
	body := `{"mode":"structured","model":"test-model","input":{},"schema":{"type":"not-a-json-schema-type"}}`
	if _, err := DecodeStructuredDecisionRequest([]byte(body)); err == nil || !strings.Contains(err.Error(), "JSON Schema") {
		t.Fatalf("error = %v, want invalid JSON Schema", err)
	}
}

func TestDecodeStructuredDecisionRequiresObjectSchema(t *testing.T) {
	body := `{"mode":"structured","model":"test-model","input":{},"schema":true}`
	if _, err := DecodeStructuredDecisionRequest([]byte(body)); err == nil || !strings.Contains(err.Error(), "JSON object") {
		t.Fatalf("DecodeStructuredDecisionRequest() error = %v, want object schema error", err)
	}
}
