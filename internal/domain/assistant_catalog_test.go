package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAssistantCatalogRowIDsAreUnique(t *testing.T) {
	seen := map[string]bool{}
	operations := map[string]bool{}
	for _, row := range AssistantCatalog() {
		if seen[row.ID] {
			t.Errorf("行 ID %s が重複している", row.ID)
		}
		seen[row.ID] = true
		operations[row.Operation] = true
	}
	if len(seen) != 74 || len(operations) != 68 {
		t.Errorf("行 %d / 操作 %d, want 74 / 68", len(seen), len(operations))
	}
}

func TestAssistantCatalogVariantsCarryActionAndMark(t *testing.T) {
	cases := []struct {
		id, operation, action string
		irreversible          bool
	}{
		{"batchTags.reject", "batchTags", "reject", true},
		{"batchTags.confirm", "batchTags", "confirm", false},
		{"updateVideoTags.remove", "updateVideoTags", "remove", false},
		{"renameTag", "renameTag", "", false},
	}
	for _, tc := range cases {
		row, ok := LookupAssistantAction(tc.id)
		if !ok {
			t.Fatalf("%s がカタログに無い", tc.id)
		}
		if row.Operation != tc.operation || row.Action != tc.action || row.Irreversible != tc.irreversible {
			t.Errorf("%s = (%s, %q, 戻せない %v), want (%s, %q, %v)",
				tc.id, row.Operation, row.Action, row.Irreversible, tc.operation, tc.action, tc.irreversible)
		}
	}
	if _, ok := LookupAssistantAction("batchTags"); ok {
		t.Error("アクションを選ぶ操作が変種なしの ID で引けてしまう")
	}
}

// The credit rows take names as the entity's own list of strings and no aliases; a merge row still looks names up.
func TestAssistantCreditRowsTakeNames(t *testing.T) {
	for _, id := range []string{"createPerson", "updatePerson", "createOrganization", "updateOrganization"} {
		row, _ := LookupAssistantAction(id)
		var schema struct {
			Properties map[string]struct {
				Items map[string]any `json:"items"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(AssistantRowParameters(row), &schema); err != nil {
			t.Fatal(err)
		}
		names, ok := schema.Properties["names"]
		if _, aliases := schema.Properties["aliases"]; !ok || aliases || names.Items["type"] != "string" {
			t.Errorf("%s の引数 = %+v, want names of strings and no aliases", id, schema.Properties)
		}
	}
	merge, _ := LookupAssistantAction("mergePeople")
	if !strings.Contains(string(AssistantRowParameters(merge)), "anyOf") {
		t.Errorf("mergePeople の names = %s, want names to look up", AssistantRowParameters(merge))
	}
}
