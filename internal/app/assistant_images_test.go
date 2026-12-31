package app

import (
	"bytes"
	"context"
	"encoding/json"
	"image"

	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/syudead/vv/internal/domain"
)

// imageRunner answers images by reference; a reference it does not hold is a 404 from the operation.
type imageRunner struct {
	*fakeToolRunner
	images map[string][]byte
}

func (r imageRunner) Image(_ context.Context, reference string) (domain.AssistantImage, error) {
	if data, ok := r.images[reference]; ok {
		return domain.AssistantImage{Bytes: data, ContentType: "image/png"}, nil
	}
	return domain.AssistantImage{}, &domain.AssistantCallError{Status: 404, Code: "not_found"}
}

// fakeWire records wire requests and answers one JSON answer.
type fakeWire struct {
	requests []domain.ClassifierWireRequest
	answer   string
}

var fakeWireFormat = domain.ClassifierWireFormat{
	Description: "Ask the judge.", QuestionTypes: []string{"noul"}, QuestionsDescription: "Keyed yes/no questions.",
}

func (w *fakeWire) WireFormat() domain.ClassifierWireFormat { return fakeWireFormat }

func (w *fakeWire) SendWire(_ context.Context, req domain.ClassifierWireRequest) (json.RawMessage, error) {
	w.requests = append(w.requests, req)
	return json.RawMessage(w.answer), nil
}

type fakeModel struct{ vision bool }

func (m fakeModel) AssistantReadiness(context.Context) (domain.AssistantStatus, error) {
	return domain.AssistantStatus{Vision: m.vision}, nil
}

// runImages runs one turn with the fixture's chat and the images the runner holds.
func (f *loopFixture) runImages(t *testing.T, images map[string][]byte) domain.AssistantTurn {
	t.Helper()
	f.a.runTurn(context.Background(), imageRunner{fakeToolRunner: f.runner, images: images}, domain.AssistantTurn{
		ID: 1, Status: domain.AssistantTurnRunning, Request: "猫が映ってる動画を探して", StartedAt: f.now,
	})
	if f.turns.finished == nil {
		t.Fatal("the turn was not finished")
	}
	return *f.turns.finished
}

const (
	frameA = "getVideoFrame?id=7&positionMs=1000"
	frameB = "getVideoFrame?id=7&positionMs=9000"
)

func TestClefSendsTheModelsRequestWithTheImagesBytes(t *testing.T) {
	args := `{"state":{"title":"Clip 7"},"images":["` + frameA + `","` + frameB + `"],` +
		`"questions":{"cat":{"type":"noul","instructions":"Is a cat visible?"}}}`
	f := newLoopFixture(t, calls(toolCall("clef", args)), text("猫が映っています。"))
	wire := &fakeWire{answer: `{"answers":{"cat":{"noul":0.94,"type":"noul"}}}`}
	f.a.clef = wire
	images := map[string][]byte{frameA: []byte("frame-a"), frameB: []byte("frame-b")}

	turn := f.runImages(t, images)

	if len(wire.requests) != 1 {
		t.Fatalf("wire calls = %d, want 1", len(wire.requests))
	}
	assertClefOffersTheWireFormat(t, f.chat.requests[0].Tools)
	want := domain.ClassifierWireRequest{
		Facts:     map[string]string{"title": "Clip 7"},
		Images:    [][]byte{[]byte("frame-a"), []byte("frame-b")},
		Questions: map[string]domain.ClassifierWireQuestion{"cat": {Type: "noul", Instructions: "Is a cat visible?"}},
	}
	if !reflect.DeepEqual(wire.requests[0], want) {
		t.Errorf("wire request = %+v, want %+v", wire.requests[0], want)
	}
	messages := f.chat.requests[1].Messages
	if result := messages[len(messages)-1]; result.Role != domain.ChatRoleTool || result.Content != wire.answer {
		t.Errorf("tool result = %+v, want Clef's answer", result)
	}
	if !turn.Judged || turn.Status != domain.AssistantTurnDone {
		t.Errorf("turn = %+v, want a done turn marked as judged", turn)
	}
	if p := turn.Progress; len(p) != 1 || p[0].Tool != "clef" || p[0].Images != 2 {
		t.Errorf("progress = %+v, want clef with 2 images", p)
	}
}

// assertClefOffersTheWireFormat checks that the clef tool takes its description and question schema from the wire.
func assertClefOffersTheWireFormat(t *testing.T, tools []domain.ToolDefinition) {
	t.Helper()
	i := slices.IndexFunc(tools, func(d domain.ToolDefinition) bool { return d.Name == "clef" })
	if i < 0 {
		t.Fatalf("tools = %+v, want clef", tools)
	}
	var params struct {
		Properties struct {
			Questions struct {
				Description          string `json:"description"`
				AdditionalProperties struct {
					Properties struct {
						Type struct {
							Enum []string `json:"enum"`
						} `json:"type"`
					} `json:"properties"`
				} `json:"additionalProperties"`
			} `json:"questions"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(tools[i].Parameters, &params); err != nil {
		t.Fatalf("clef parameters = %s: %v", tools[i].Parameters, err)
	}
	q := params.Properties.Questions
	if tools[i].Description != fakeWireFormat.Description || q.Description != fakeWireFormat.QuestionsDescription ||
		!slices.Equal(q.AdditionalProperties.Properties.Type.Enum, fakeWireFormat.QuestionTypes) {
		t.Errorf("clef = %+v, want the wire's format %+v", tools[i], fakeWireFormat)
	}
}

func TestClefSendsNothingWhenAReferenceCannotBeRead(t *testing.T) {
	args := `{"images":["` + frameA + `","getVideoFrame?id=99&positionMs=0"],"questions":{"cat":{"type":"noul","instructions":"Cat?"}}}`
	f := newLoopFixture(t, calls(toolCall("clef", args)), text("確かめられませんでした。"))
	wire := &fakeWire{}
	f.a.clef = wire

	turn := f.runImages(t, map[string][]byte{frameA: []byte("frame-a")})

	if len(wire.requests) != 0 {
		t.Errorf("wire calls = %d, want none", len(wire.requests))
	}
	messages := f.chat.requests[1].Messages
	result := messages[len(messages)-1]
	if !strings.Contains(result.Content, `"error"`) || !strings.Contains(result.Content, "id=99") {
		t.Errorf("tool result = %s, want an error naming the reference", result.Content)
	}
	if turn.Judged || turn.Progress[0].Error == "" {
		t.Errorf("turn = %+v, want a failed step and no judged mark", turn)
	}
}

func TestViewImagesAttachesTheImagesForAVisionModelOnly(t *testing.T) {
	args := `{"images":["` + frameA + `","` + frameB + `"]}`
	images := map[string][]byte{frameA: testPNG(t, 2048, 1024), frameB: testPNG(t, 320, 180)}

	f := newLoopFixture(t, calls(toolCall("view_images", args)), text("猫が映っています。"))
	f.a.model = fakeModel{vision: true}
	turn := f.runImages(t, images)

	if !slices.Contains(f.chat.toolNames(0), "view_images") {
		t.Fatalf("tools = %v, want view_images for a vision model", f.chat.toolNames(0))
	}
	messages := f.chat.requests[1].Messages
	result, attached := messages[len(messages)-2], messages[len(messages)-1]
	if result.Role != domain.ChatRoleTool || result.Content != `{"attached":2}` {
		t.Errorf("tool result = %+v, want attached: 2", result)
	}
	if attached.Role != domain.ChatRoleUser || len(attached.Images) != 2 || !strings.Contains(attached.Content, frameB) {
		t.Fatalf("last message = %+v, want a user message with both images", attached)
	}
	large, _, err := image.DecodeConfig(bytes.NewReader(attached.Images[0]))
	if err != nil || large.Width != 1024 || large.Height != 512 {
		t.Errorf("first image = %dx%d (%v), want it downscaled to 1024x512", large.Width, large.Height, err)
	}
	if !bytes.Equal(attached.Images[1], images[frameB]) {
		t.Error("the small image was changed")
	}
	if p := turn.Progress; len(p) != 1 || p[0].Images != 2 {
		t.Errorf("progress = %+v, want view_images with 2 images", p)
	}

	f = newLoopFixture(t, calls(toolCall("view_images", args)), text("見られません。"))
	f.a.model = fakeModel{vision: false}
	f.runImages(t, images)
	if slices.Contains(f.chat.toolNames(0), "view_images") {
		t.Errorf("tools = %v, want no view_images without vision", f.chat.toolNames(0))
	}
	if last := f.chat.requests[1].Messages; len(last[len(last)-1].Images) != 0 {
		t.Error("images were attached for a model without vision")
	}
}

// A view_images call whose later image cannot be decoded attaches none of its images, and a successful call in the
// same round keeps each attached image beside its own reference.
func TestViewImagesAttachesNothingFromACallThatFails(t *testing.T) {
	const broken = "getCover?id=3"
	failing := `{"images":["` + frameB + `","` + broken + `"]}`
	f := newLoopFixture(t,
		calls(toolCall("view_images", failing), toolCall("view_images", `{"images":["`+frameA+`"]}`)),
		text("猫が映っています。"))
	f.a.model = fakeModel{vision: true}
	frame := testPNG(t, 320, 180)

	f.runImages(t, map[string][]byte{frameA: frame, frameB: testPNG(t, 64, 64), broken: []byte("not an image")})

	messages := f.chat.requests[1].Messages
	failed, attached := messages[len(messages)-3], messages[len(messages)-1]
	if !strings.Contains(failed.Content, `"error"`) || !strings.Contains(failed.Content, broken) {
		t.Errorf("first result = %s, want an error naming %s", failed.Content, broken)
	}
	if len(attached.Images) != 1 || !bytes.Equal(attached.Images[0], frame) {
		t.Fatalf("attached images = %d, want only the image of the successful call", len(attached.Images))
	}
	if !strings.Contains(attached.Content, frameA) || strings.Contains(attached.Content, frameB) {
		t.Errorf("attached message = %q, want only %s named", attached.Content, frameA)
	}
}

// Some models write nested arguments as JSON strings; clef reads them as the values they hold.
func TestClefReadsArgumentsWrittenAsJSONStrings(t *testing.T) {
	args := `{"images":"[\"` + frameA + `\"]","questions":"{\"cat\":{\"type\":\"noul\",\"instructions\":\"Cat?\"}}","state":"{}"}`
	f := newLoopFixture(t, calls(toolCall("clef", args)), text("猫が映っています。"))
	wire := &fakeWire{answer: `{"answers":{}}`}
	f.a.clef = wire

	f.runImages(t, map[string][]byte{frameA: []byte("frame-a")})

	if len(wire.requests) != 1 || len(wire.requests[0].Images) != 1 || wire.requests[0].Questions["cat"].Instructions != "Cat?" {
		t.Fatalf("wire requests = %+v, want the decoded image and question", wire.requests)
	}
}

// What the model saw in images is in no text result, so after view_images an answer with numbers of its own stands.
func TestAnAnswerAfterViewImagesSkipsTheGroundingCheck(t *testing.T) {
	args := `{"images":["` + frameA + `"]}`
	f := newLoopFixture(t, calls(toolCall("view_images", args)), text("映っているのは 12 人です。"))
	f.a.model = fakeModel{vision: true}

	turn := f.runImages(t, map[string][]byte{frameA: testPNG(t, 320, 180)})

	if turn.Status != domain.AssistantTurnDone || turn.Answer != "映っているのは 12 人です。" {
		t.Fatalf("turn = %+v, want the answer shown", turn)
	}
}
