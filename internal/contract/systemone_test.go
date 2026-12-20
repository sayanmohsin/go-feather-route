package contract

import (
	"fmt"
	"strings"
	"testing"
)

const validSystemOneRequest = `{
  "model":"jev-test",
  "state":{"tables":[{"name":"orders"}]},
  "questions":{
    "category":{"type":"choice","criteria":{"entity":null,"event":null}},
    "sensitive":{"type":"noul","criteria":{"true":"sensitive","false":"safe"}},
    "quality":{"type":"score","criteria":["low","high"]}
  }
}`

func TestDecodeSystemOneRequestAcceptsTypedQuestions(t *testing.T) {
	request, err := DecodeSystemOneRequest([]byte(validSystemOneRequest))
	if err != nil {
		t.Fatal(err)
	}
	if request.Model != "jev-test" || len(request.Questions) != 3 {
		t.Fatalf("request = %+v", request)
	}
}

func TestDecodeSystemOneRequestRejectsInvalidQuestions(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "missing model", body: `{"state":null,"questions":{"x":{"type":"noul"}}}`, want: "valid model"},
		{name: "missing state", body: `{"model":"m","questions":{"x":{"type":"noul"}}}`, want: "valid JSON state"},
		{name: "empty questions", body: `{"model":"m","state":null,"questions":{}}`, want: "contain questions"},
		{name: "unknown type", body: `{"model":"m","state":null,"questions":{"x":{"type":"text"}}}`, want: "unsupported question type"},
		{name: "empty choice", body: `{"model":"m","state":null,"questions":{"x":{"type":"choice","criteria":{}}}}`, want: "non-empty object"},
		{name: "short score", body: `{"model":"m","state":null,"questions":{"x":{"type":"score","criteria":["only"]}}}`, want: "at least two"},
		{name: "invalid noul criteria", body: `{"model":"m","state":null,"questions":{"x":{"type":"noul","criteria":{"maybe":null}}}}`, want: "unsupported key"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := DecodeSystemOneRequest([]byte(test.body))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestValidateSystemOneResponseAcceptsChoiceNoulAndScore(t *testing.T) {
	request, err := DecodeSystemOneRequest([]byte(validSystemOneRequest))
	if err != nil {
		t.Fatal(err)
	}
	response := []byte(`{
      "model":"jev-test",
      "answers":{
        "category":{"type":"choice","choice":"entity","confidence":0.9,"probabilities":{"entity":0.9,"event":0.1}},
        "sensitive":{"type":"noul","noul":0.95},
        "quality":{"type":"score","score":0.8,"confidence":0.75,"legend":{"0":"low","1":"high"},"probabilities":{"0":0.2,"1":0.8}}
      },
      "usage":{"input_tokens":17,"output_tokens":8}
    }`)
	validated, err := ValidateSystemOneResponse(request, response)
	if err != nil {
		t.Fatal(err)
	}
	if validated.Usage.InputTokens != 17 || validated.Usage.OutputTokens != 8 {
		t.Fatalf("usage = %+v", validated.Usage)
	}
}

func TestValidateSystemOneResponseRejectsMalformedAnswers(t *testing.T) {
	request, err := DecodeSystemOneRequest([]byte(validSystemOneRequest))
	if err != nil {
		t.Fatal(err)
	}
	base := `{"model":"jev-test","answers":%s,"usage":{"input_tokens":1,"output_tokens":1}}`
	tests := []struct {
		name    string
		answers string
		want    string
	}{
		{name: "missing answer", answers: `{"category":{"type":"choice","choice":"entity","confidence":1,"probabilities":{"entity":1,"event":0}},"sensitive":{"type":"noul","noul":0.5}}`, want: "incomplete"},
		{name: "unknown choice", answers: `{"category":{"type":"choice","choice":"other","confidence":1,"probabilities":{"entity":1,"event":0}},"sensitive":{"type":"noul","noul":0.5},"quality":{"type":"score","score":1,"confidence":1,"legend":{"0":"low","1":"high"},"probabilities":{"0":0,"1":1}}}`, want: "was not declared"},
		{name: "missing probability", answers: `{"category":{"type":"choice","choice":"entity","confidence":1,"probabilities":{"entity":1}},"sensitive":{"type":"noul","noul":0.5},"quality":{"type":"score","score":1,"confidence":1,"legend":{"0":"low","1":"high"},"probabilities":{"0":0,"1":1}}}`, want: "exactly the declared"},
		{name: "invalid confidence", answers: `{"category":{"type":"choice","choice":"entity","confidence":2,"probabilities":{"entity":1,"event":0}},"sensitive":{"type":"noul","noul":0.5},"quality":{"type":"score","score":1,"confidence":1,"legend":{"0":"low","1":"high"},"probabilities":{"0":0,"1":1}}}`, want: "confidence"},
		{name: "invalid noul", answers: `{"category":{"type":"choice","choice":"entity","confidence":1,"probabilities":{"entity":1,"event":0}},"sensitive":{"type":"noul","noul":-0.1},"quality":{"type":"score","score":1,"confidence":1,"legend":{"0":"low","1":"high"},"probabilities":{"0":0,"1":1}}}`, want: "noul answer"},
		{name: "missing legend", answers: `{"category":{"type":"choice","choice":"entity","confidence":1,"probabilities":{"entity":1,"event":0}},"sensitive":{"type":"noul","noul":0.5},"quality":{"type":"score","score":1,"confidence":1,"probabilities":{"0":0,"1":1}}}`, want: "legend"},
		{name: "invalid usage", answers: `{"category":{"type":"choice","choice":"entity","confidence":1,"probabilities":{"entity":1,"event":0}},"sensitive":{"type":"noul","noul":0.5},"quality":{"type":"score","score":1,"confidence":1,"legend":{"0":"low","1":"high"},"probabilities":{"0":0,"1":1}}}`, want: "usage"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			body := fmt.Sprintf(base, test.answers)
			if test.name == "invalid usage" {
				body = strings.Replace(body, `"input_tokens":1`, `"input_tokens":-1`, 1)
			}
			_, err := ValidateSystemOneResponse(request, []byte(body))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestValidateSystemOneResponseRejectsNullNumbers(t *testing.T) {
	request, err := DecodeSystemOneRequest([]byte(validSystemOneRequest))
	if err != nil {
		t.Fatal(err)
	}
	valid := `{"model":"m","answers":{"category":{"type":"choice","choice":"entity","confidence":1,"probabilities":{"entity":1,"event":0}},"sensitive":{"type":"noul","noul":0},"quality":{"type":"score","score":0,"confidence":0,"legend":{"0":"low","1":"high"},"probabilities":{"0":1,"1":0}}},"usage":{"input_tokens":0,"output_tokens":0}}`
	if _, err := ValidateSystemOneResponse(request, []byte(valid)); err != nil {
		t.Fatalf("zero values should be valid: %v", err)
	}
	for _, field := range []string{`"noul":0`, `"score":0`, `"confidence":1`, `"event":0`} {
		t.Run(field, func(t *testing.T) {
			invalid := strings.Replace(valid, field, strings.Split(field, ":")[0]+":null", 1)
			if _, err := ValidateSystemOneResponse(request, []byte(invalid)); err == nil {
				t.Fatalf("accepted null for %s", field)
			}
		})
	}
}
