package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/sayanmohsin/go-feather-route/internal/usage"
)

// SystemOneRequest is the provider-neutral typed decision request accepted by
// the gateway. State and question descriptions remain arbitrary JSON values.
type SystemOneRequest struct {
	Model     string                       `json:"model"`
	State     json.RawMessage              `json:"state"`
	Questions map[string]SystemOneQuestion `json:"questions"`
}

// SystemOneQuestion is the common wire envelope for the three TypeSafe
// question kinds. Criteria is validated according to Type.
type SystemOneQuestion struct {
	Type         string          `json:"type"`
	Instructions json.RawMessage `json:"instructions,omitempty"`
	Criteria     json.RawMessage `json:"criteria,omitempty"`
}

// SystemOneUsage contains the token fields returned by the typed provider.
type SystemOneUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// SystemOneResponse is the validated typed provider response. Answer bodies
// remain raw JSON so the gateway preserves provider extensions such as score
// legends without coupling Cloud to a Go response model.
type SystemOneResponse struct {
	Model   string                     `json:"model"`
	Answers map[string]json.RawMessage `json:"answers"`
	Usage   SystemOneUsage             `json:"usage"`
}

// DecodeSystemOneRequest validates a request before it is sent upstream.
func DecodeSystemOneRequest(data []byte) (SystemOneRequest, error) {
	var request struct {
		Model     string                       `json:"model"`
		State     json.RawMessage              `json:"state"`
		Questions map[string]SystemOneQuestion `json:"questions"`
	}
	if err := json.Unmarshal(data, &request); err != nil {
		return SystemOneRequest{}, fmt.Errorf("invalid systemOne request JSON: %w", err)
	}
	if strings.TrimSpace(request.Model) == "" {
		return SystemOneRequest{}, errors.New("systemOne request must contain a valid model")
	}
	if len(request.State) == 0 || !json.Valid(request.State) {
		return SystemOneRequest{}, errors.New("systemOne request must contain valid JSON state")
	}
	if len(request.Questions) == 0 {
		return SystemOneRequest{}, errors.New("systemOne request must contain questions")
	}
	for name, question := range request.Questions {
		if strings.TrimSpace(name) == "" {
			return SystemOneRequest{}, errors.New("systemOne question names must not be empty")
		}
		if err := validateSystemOneQuestion(question); err != nil {
			return SystemOneRequest{}, fmt.Errorf("systemOne question %q: %w", name, err)
		}
	}
	return SystemOneRequest{Model: request.Model, State: request.State, Questions: request.Questions}, nil
}

func validateSystemOneQuestion(question SystemOneQuestion) error {
	if question.Instructions != nil && !json.Valid(question.Instructions) {
		return errors.New("instructions must be valid JSON")
	}
	switch question.Type {
	case "noul":
		return validateNoulCriteria(question.Criteria)
	case "choice":
		return validateChoiceCriteria(question.Criteria)
	case "score":
		return validateScoreCriteria(question.Criteria)
	default:
		return fmt.Errorf("unsupported question type %q", question.Type)
	}
}

func validateNoulCriteria(criteria json.RawMessage) error {
	if len(criteria) == 0 || bytes.Equal(criteria, []byte("null")) {
		return nil
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(criteria, &values); err != nil {
		return errors.New("noul criteria must be an object or null")
	}
	for key, value := range values {
		if key != "true" && key != "false" {
			return fmt.Errorf("noul criteria contains unsupported key %q", key)
		}
		if !json.Valid(value) {
			return fmt.Errorf("noul criteria %q must be valid JSON", key)
		}
	}
	return nil
}

func validateChoiceCriteria(criteria json.RawMessage) error {
	var values map[string]json.RawMessage
	if len(criteria) == 0 || json.Unmarshal(criteria, &values) != nil || len(values) == 0 {
		return errors.New("choice criteria must be a non-empty object")
	}
	for key, value := range values {
		if strings.TrimSpace(key) == "" || !json.Valid(value) {
			return errors.New("choice criteria must contain non-empty labels with valid JSON descriptions")
		}
	}
	return nil
}

func validateScoreCriteria(criteria json.RawMessage) error {
	var values []json.RawMessage
	if len(criteria) == 0 || json.Unmarshal(criteria, &values) != nil || len(values) < 2 {
		return errors.New("score criteria must contain at least two entries")
	}
	for _, value := range values {
		if !json.Valid(value) {
			return errors.New("score criteria must contain valid JSON descriptions")
		}
	}
	return nil
}

// ValidateSystemOneResponse validates a typed provider response against the
// questions that produced it and returns its normalized token usage.
func ValidateSystemOneResponse(request SystemOneRequest, data []byte) (SystemOneResponse, error) {
	var response struct {
		Model   string                     `json:"model"`
		Answers map[string]json.RawMessage `json:"answers"`
		Usage   json.RawMessage            `json:"usage"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return SystemOneResponse{}, fmt.Errorf("provider returned invalid systemOne JSON: %w", err)
	}
	if strings.TrimSpace(response.Model) == "" {
		return SystemOneResponse{}, errors.New("provider systemOne response is missing model")
	}
	if len(response.Answers) != len(request.Questions) {
		return SystemOneResponse{}, errors.New("provider systemOne response has an incomplete answer set")
	}
	for name, question := range request.Questions {
		answer, ok := response.Answers[name]
		if !ok {
			return SystemOneResponse{}, fmt.Errorf("provider systemOne response omitted answer %q", name)
		}
		if err := validateSystemOneAnswer(question, answer); err != nil {
			return SystemOneResponse{}, fmt.Errorf("provider systemOne answer %q: %w", name, err)
		}
	}
	usage, err := decodeSystemOneUsage(response.Usage)
	if err != nil {
		return SystemOneResponse{}, err
	}
	return SystemOneResponse{Model: response.Model, Answers: response.Answers, Usage: usage}, nil
}

func decodeSystemOneUsage(data json.RawMessage) (SystemOneUsage, error) {
	var fields map[string]json.RawMessage
	if len(data) == 0 || json.Unmarshal(data, &fields) != nil || fields == nil {
		return SystemOneUsage{}, errors.New("provider systemOne usage must be an object")
	}
	input, inputOK := fields["input_tokens"]
	output, outputOK := fields["output_tokens"]
	if !inputOK || !outputOK || bytes.Equal(bytes.TrimSpace(input), []byte("null")) || bytes.Equal(bytes.TrimSpace(output), []byte("null")) {
		return SystemOneUsage{}, errors.New("provider systemOne usage must contain input_tokens and output_tokens")
	}
	var usage SystemOneUsage
	if err := json.Unmarshal(data, &usage); err != nil || usage.InputTokens < 0 || usage.OutputTokens < 0 {
		return SystemOneUsage{}, errors.New("provider systemOne usage must contain non-negative integer tokens")
	}
	return usage, nil
}

func validateSystemOneAnswer(question SystemOneQuestion, data json.RawMessage) error {
	var answer map[string]json.RawMessage
	if err := json.Unmarshal(data, &answer); err != nil {
		return errors.New("answer must be an object")
	}
	var answerType string
	if err := json.Unmarshal(answer["type"], &answerType); err != nil || answerType != question.Type {
		return fmt.Errorf("answer type must be %q", question.Type)
	}
	switch question.Type {
	case "noul":
		var noul *float64
		if err := json.Unmarshal(answer["noul"], &noul); err != nil || noul == nil || !probability(*noul) {
			return errors.New("noul answer must be a probability")
		}
	case "choice":
		var choice string
		if err := json.Unmarshal(answer["choice"], &choice); err != nil {
			return errors.New("choice answer must contain a label")
		}
		var criteria map[string]json.RawMessage
		_ = json.Unmarshal(question.Criteria, &criteria)
		if _, ok := criteria[choice]; !ok {
			return fmt.Errorf("choice %q was not declared", choice)
		}
		if err := validateConfidence(answer); err != nil {
			return err
		}
		return validateProbabilities(answer["probabilities"], mapKeys(criteria))
	case "score":
		var score *float64
		if err := json.Unmarshal(answer["score"], &score); err != nil || score == nil || math.IsNaN(*score) || math.IsInf(*score, 0) {
			return errors.New("score answer must be finite")
		}
		if err := validateConfidence(answer); err != nil {
			return err
		}
		var criteria []json.RawMessage
		_ = json.Unmarshal(question.Criteria, &criteria)
		keys := make([]string, len(criteria))
		for index := range criteria {
			keys[index] = strconv.Itoa(index)
		}
		if err := validateProbabilities(answer["probabilities"], keys); err != nil {
			return err
		}
		return validateLegend(answer["legend"], keys)
	default:
		return fmt.Errorf("unsupported question type %q", question.Type)
	}
	return nil
}

func validateLegend(data json.RawMessage, expected []string) error {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(data, &values); err != nil || len(values) != len(expected) {
		return errors.New("legend must contain exactly the declared score levels")
	}
	for _, key := range expected {
		value, ok := values[key]
		if !ok || !json.Valid(value) {
			return fmt.Errorf("legend for %q is invalid or missing", key)
		}
	}
	return nil
}

func validateConfidence(answer map[string]json.RawMessage) error {
	var confidence *float64
	if err := json.Unmarshal(answer["confidence"], &confidence); err != nil || confidence == nil || !probability(*confidence) {
		return errors.New("confidence must be a probability")
	}
	return nil
}

func validateProbabilities(data json.RawMessage, expected []string) error {
	var values map[string]*float64
	if err := json.Unmarshal(data, &values); err != nil || len(values) != len(expected) {
		return errors.New("probabilities must contain exactly the declared outcomes")
	}
	for _, key := range expected {
		value, ok := values[key]
		if !ok || value == nil || !probability(*value) {
			return fmt.Errorf("probability for %q is invalid or missing", key)
		}
	}
	return nil
}

func mapKeys(values map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	return keys
}

func probability(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 1
}

// SystemOneUsageTokens adapts typed usage to the gateway usage reporter.
func SystemOneUsageTokens(response SystemOneResponse) usage.Tokens {
	return usage.Tokens{
		Input:  response.Usage.InputTokens,
		Output: response.Usage.OutputTokens,
		Total:  response.Usage.InputTokens + response.Usage.OutputTokens,
	}
}
