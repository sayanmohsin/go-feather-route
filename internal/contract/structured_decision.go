package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const structuredSchemaID = "urn:go-feather-route:decision-schema"

// StructuredDecisionRequest selects chat-based decision output explicitly.
type StructuredDecisionRequest struct {
	Mode   string          `json:"mode"`
	Model  string          `json:"model"`
	Input  json.RawMessage `json:"input"`
	Schema json.RawMessage `json:"schema"`
}

// StructuredDecisionResponse records which explicit decision path and
// provider produced the schema-validated result.
type StructuredDecisionResponse struct {
	Mode     string          `json:"mode"`
	Provider string          `json:"provider"`
	Model    string          `json:"model"`
	Result   json.RawMessage `json:"result"`
	Usage    json.RawMessage `json:"usage,omitempty"`
}

// DecodeStructuredDecisionRequest validates required request fields.
func DecodeStructuredDecisionRequest(data []byte) (StructuredDecisionRequest, error) {
	var request StructuredDecisionRequest
	if err := json.Unmarshal(data, &request); err != nil {
		return StructuredDecisionRequest{}, fmt.Errorf("invalid structured decision JSON: %w", err)
	}
	if request.Mode != "structured" {
		return StructuredDecisionRequest{}, errors.New("decision mode must be explicitly set to structured")
	}
	if strings.TrimSpace(request.Model) == "" {
		return StructuredDecisionRequest{}, errors.New("structured decision request must contain a model")
	}
	if len(request.Input) == 0 || !json.Valid(request.Input) {
		return StructuredDecisionRequest{}, errors.New("structured decision input must be valid JSON")
	}
	if len(request.Schema) == 0 || !json.Valid(request.Schema) {
		return StructuredDecisionRequest{}, errors.New("structured decision schema must be valid JSON")
	}
	var schemaObject map[string]json.RawMessage
	if err := json.Unmarshal(request.Schema, &schemaObject); err != nil || schemaObject == nil {
		return StructuredDecisionRequest{}, errors.New("structured decision schema must be a JSON object")
	}
	if err := validateLocalSchemaReferences(request.Schema); err != nil {
		return StructuredDecisionRequest{}, err
	}
	if _, err := ValidateStructuredOutput(request.Schema, []byte(`null`)); err != nil {
		var validationErr *jsonschema.ValidationError
		if !errors.As(err, &validationErr) {
			return StructuredDecisionRequest{}, fmt.Errorf("invalid JSON Schema: %w", err)
		}
	}
	return request, nil
}

// ValidateStructuredOutput validates JSON data against a supplied schema.
// Schemas are compiled from memory and cannot fetch remote references.
func ValidateStructuredOutput(schemaJSON, output []byte) (json.RawMessage, error) {
	if !json.Valid(output) {
		return nil, errors.New("structured decision output is not valid JSON")
	}
	document, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaJSON))
	if err != nil {
		return nil, fmt.Errorf("invalid JSON Schema: %w", err)
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(structuredSchemaID, document); err != nil {
		return nil, fmt.Errorf("invalid JSON Schema: %w", err)
	}
	schema, err := compiler.Compile(structuredSchemaID)
	if err != nil {
		return nil, fmt.Errorf("invalid JSON Schema: %w", err)
	}
	var value any
	if err := json.Unmarshal(output, &value); err != nil {
		return nil, errors.New("structured decision output is not valid JSON")
	}
	if err := schema.Validate(value); err != nil {
		return nil, fmt.Errorf("structured decision output does not match schema: %w", err)
	}
	return append(json.RawMessage(nil), output...), nil
}

func validateLocalSchemaReferences(data []byte) error {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return fmt.Errorf("invalid JSON Schema: %w", err)
	}
	var visit func(any) error
	visit = func(value any) error {
		switch typed := value.(type) {
		case map[string]any:
			for key, child := range typed {
				if key == "$ref" || key == "$dynamicRef" {
					ref, ok := child.(string)
					if !ok || !strings.HasPrefix(ref, "#") {
						return errors.New("structured decision schemas may use local references only")
					}
				}
				if err := visit(child); err != nil {
					return err
				}
			}
		case []any:
			for _, child := range typed {
				if err := visit(child); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return visit(value)
}
