package httpapi

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/syudead/vv/internal/domain"
)

func TestWriteCallSplitsASchemaRowsArgumentsAfterValidation(t *testing.T) {
	runner := &ActionRunner{}
	call, err := runner.WriteCall("putVideoProgress", json.RawMessage(`{"id":"11","body":{"positionMs":1500}}`))
	if err != nil {
		t.Fatalf("WriteCall() error = %v", err)
	}
	if call.ActionID != "putVideoProgress" || call.Path["id"] != "11" || call.Body["positionMs"] != float64(1500) {
		t.Fatalf("call = %+v", call)
	}
	for name, args := range map[string]string{
		"a body without positionMs": `{"id":11,"body":{}}`,
		"no path id":                `{"body":{"positionMs":1500}}`,
	} {
		if _, err := runner.WriteCall("putVideoProgress", json.RawMessage(args)); !errors.Is(err, domain.ErrAssistantInvalidArguments) {
			t.Errorf("%s: error = %v, want invalid arguments", name, err)
		}
	}
	if _, err := runner.WriteCall("createTag", json.RawMessage(`{}`)); !errors.Is(err, domain.ErrAssistantActionUnknown) {
		t.Errorf("a name-based row: error = %v, want unknown", err)
	}
}
