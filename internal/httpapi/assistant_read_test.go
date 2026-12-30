package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"testing"

	"github.com/syudead/vv/internal/domain"
)

// The runner reaches the real handlers for a read: the query reaches the service and the body is the handler's.
func TestActionRunnerReadsThroughTheScreenHandler(t *testing.T) {
	tags := &fakeTags{tags: []domain.Tag{{ID: 3, Name: "karaoke", Synonyms: []string{}}}}
	_, runner := NewServer(testServerOptions(Options{Tags: tags, Auth: ownerAuth{}, Assets: emptyAssets{}}))

	result, err := runner.Read(context.Background(), domain.AssistantRead{
		Operation: "listTags", Arguments: json.RawMessage(`{"q":"kara","limit":5}`),
	})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if tags.lastListQuery.Search != "kara" || tags.lastListQuery.Limit != 5 {
		t.Errorf("サービスに渡った条件 = %+v, want q=kara limit=5", tags.lastListQuery)
	}
	var page struct {
		Items []struct {
			Name string `json:"name"`
		} `json:"items"`
	}
	if err := json.Unmarshal(result.Body, &page); err != nil || len(page.Items) != 1 || page.Items[0].Name != "karaoke" {
		t.Errorf("結果 = %s (%v), want ハンドラーのタグ一覧", result.Body, err)
	}
}

// A query argument the model wrote as text, or as one item where the spec takes an array, is read as the URL would
// carry it; text that is not a number still fails the schema.
func TestActionRunnerReadsQueryArgumentsAsTheirWireText(t *testing.T) {
	tags := &fakeTags{tags: []domain.Tag{{ID: 3, Name: "karaoke", Synonyms: []string{}}}}
	_, runner := NewServer(testServerOptions(Options{Tags: tags, Auth: ownerAuth{}, Assets: emptyAssets{}}))

	if _, err := runner.Read(context.Background(), domain.AssistantRead{
		Operation: "listTags", Arguments: json.RawMessage(`{"limit":"5","unused":"false","cursor":"null","q":null}`),
	}); err != nil || tags.lastListQuery.Limit != 5 {
		t.Fatalf("Read: %v, query = %+v", err, tags.lastListQuery)
	}
	_, err := runner.Read(context.Background(), domain.AssistantRead{
		Operation: "listTags", Arguments: json.RawMessage(`{"limit":"many"}`),
	})
	if !errors.Is(err, domain.ErrAssistantInvalidArguments) {
		t.Fatalf("Read(limit=many) error = %v", err)
	}
}

type storedPersonImage struct {
	PersonImages
	image domain.PersonImage
}

func (s storedPersonImage) CreditImage(context.Context, domain.CreditKind, int64) (domain.PersonImage, error) {
	return s.image, nil
}

// An image operation answers a reference, and the reference reads back the handler's bytes and content type.
func TestActionRunnerAnswersAnImageAsAReferenceThatReadsBack(t *testing.T) {
	images := storedPersonImage{image: domain.PersonImage{JPEG: []byte("jpeg-bytes"), Width: 2, Height: 2}}
	_, runner := NewServer(testServerOptions(Options{PersonImages: images, Auth: ownerAuth{}, Assets: emptyAssets{}}))

	result, err := runner.Read(context.Background(), domain.AssistantRead{
		Operation: "getPersonImage", Arguments: json.RawMessage(`{"id":9}`),
	})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	var reference struct {
		Image       string `json:"image"`
		ContentType string `json:"contentType"`
	}
	if err := json.Unmarshal(result.Body, &reference); err != nil {
		t.Fatalf("参照を読めない: %s", result.Body)
	}
	if reference.Image != "getPersonImage?id=9" || reference.ContentType != "image/jpeg" {
		t.Errorf("参照 = %+v, want getPersonImage?id=9 と image/jpeg", reference)
	}

	image, err := runner.Image(context.Background(), reference.Image)
	if err != nil {
		t.Fatalf("Image: %v", err)
	}
	if string(image.Bytes) != "jpeg-bytes" || image.ContentType != "image/jpeg" {
		t.Errorf("画像 = %q %s, want ハンドラーのバイト列と image/jpeg", image.Bytes, image.ContentType)
	}
}

// A frame read answers a reference that keeps its query, so reading the reference asks for the same frame.
func TestActionRunnerReadsAVideoFrameBackFromItsReference(t *testing.T) {
	api := &stubAPI{respond: func(*http.Request) (int, string) { return http.StatusOK, "png-bytes" }}
	runner := &ActionRunner{api: api}

	result, err := runner.Read(context.Background(), domain.AssistantRead{
		Operation: "getVideoFrame", Arguments: json.RawMessage(`{"id":7,"positionMs":1500}`),
	})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	var reference struct {
		Image string `json:"image"`
	}
	if err := json.Unmarshal(result.Body, &reference); err != nil || reference.Image != "getVideoFrame?id=7&positionMs=1500" {
		t.Fatalf("結果 = %s, want getVideoFrame?id=7&positionMs=1500 の参照", result.Body)
	}
	image, err := runner.Image(context.Background(), reference.Image)
	if err != nil {
		t.Fatalf("Image: %v", err)
	}
	if string(image.Bytes) != "png-bytes" {
		t.Errorf("画像 = %q, want フレームのバイト列", image.Bytes)
	}
	if len(api.calls) != 2 || api.calls[1].target != "/api/videos/7/frame?positionMs=1500" {
		t.Errorf("呼び出し = %+v, want 2 回目も同じフレームの GET", api.calls)
	}
}

func TestActionRunnerRefusesReadsOutsideTheReadTools(t *testing.T) {
	cases := []struct {
		name, operation, args string
		want                  error
	}{
		{"対象外の操作", "getAccount", `{}`, domain.ErrAssistantNotReadTool},
		{"書き込みの操作", "deleteTag", `{"id":1}`, domain.ErrAssistantNotReadTool},
		{"ない操作", "listEverything", `{}`, domain.ErrAssistantNotReadTool},
		{"スキーマに合わない引数", "listTags", `{"limit":"many"}`, domain.ErrAssistantInvalidArguments},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := &stubAPI{}
			runner := &ActionRunner{api: api}
			_, err := runner.Read(context.Background(), domain.AssistantRead{
				Operation: tc.operation, Arguments: json.RawMessage(tc.args),
			})
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			if len(api.calls) != 0 {
				t.Errorf("拒否する前にハンドラーを %d 回呼んだ", len(api.calls))
			}
		})
	}
}

// The refusal of an excluded operation carries the reason and the page the assistant answers with.
func TestActionRunnerExplainsAnExcludedRead(t *testing.T) {
	runner := &ActionRunner{api: &stubAPI{}}
	_, err := runner.Read(context.Background(), domain.AssistantRead{Operation: "listWebhooks"})
	var excluded *domain.AssistantExcludedError
	if !errors.As(err, &excluded) {
		t.Fatalf("err = %v, want *domain.AssistantExcludedError", err)
	}
	if excluded.Exclusion.Page != "/settings/api" || excluded.Exclusion.Reason == "" {
		t.Errorf("除外 = %+v, want 理由とAPI の設定ページ", excluded.Exclusion)
	}
}

func TestActionRunnerMasksURLCredentialsInReadResults(t *testing.T) {
	api := &stubAPI{respond: func(*http.Request) (int, string) {
		return http.StatusOK, `{"endpoint":"socks5://user:pass@host:1080","plain":"http://host/a@b"}`
	}}
	runner := &ActionRunner{api: api}
	result, err := runner.Read(context.Background(), domain.AssistantRead{Operation: "getOllamaSettings"})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	want := `{"endpoint":"socks5://***@host:1080","plain":"http://host/a@b"}`
	if string(result.Body) != want {
		t.Errorf("結果 = %s, want %s", result.Body, want)
	}
}

// A schema row's body is checked against the operation's schema before the handler runs.
func TestActionRunnerValidatesASchemaRowsBodyBeforeTheCall(t *testing.T) {
	api := &stubAPI{}
	runner := &ActionRunner{api: api}
	call := domain.AssistantCall{
		ActionID: "putVideoProgress", Path: map[string]string{"id": "4"},
		Body: map[string]any{"positionMs": "someone"},
	}

	_, err := runner.Run(context.Background(), call)
	if !errors.Is(err, domain.ErrAssistantInvalidArguments) || len(api.calls) != 0 {
		t.Fatalf("err = %v, 呼び出し %d 回, want 呼ぶ前の ErrAssistantInvalidArguments", err, len(api.calls))
	}

	call.Body["positionMs"] = 5
	if _, err := runner.Run(context.Background(), call); err != nil {
		t.Fatalf("正しい本文で Run: %v", err)
	}
	if len(api.calls) != 1 || api.calls[0].target != "/api/videos/4/progress" {
		t.Errorf("呼び出し = %+v, want 1 回の保存", api.calls)
	}
}

func TestActionRunnerToolsCarryTheirKindsAndSchemas(t *testing.T) {
	tools := map[string]domain.AssistantTool{}
	for _, tool := range (&ActionRunner{}).Tools() {
		tools[tool.Name] = tool
	}

	if read := tools["listTags"]; read.Kind != domain.AssistantToolRead || len(read.Parameters) == 0 || read.Summary == "" {
		t.Errorf("listTags = %+v, want 引数のスキーマと要約のある読み取り", read)
	}
	if image := tools["getVideoFrame"]; image.Kind != domain.AssistantToolRead || !image.Image {
		t.Errorf("getVideoFrame = %+v, want 画像の読み取り", image)
	}
	if excluded := tools["listWebhooks"]; excluded.Kind != domain.AssistantToolExcluded || excluded.Exclusion == nil {
		t.Errorf("listWebhooks = %+v, want 理由つきの対象外", excluded)
	}
	details := tools["setVideoDetails"]
	if details.Kind != domain.AssistantToolWrite || details.Row == nil || !details.Row.Schema || len(details.Parameters) == 0 {
		t.Errorf("setVideoDetails = %+v, want スキーマ行の書き込み", details)
	}
	if named := tools["updateVideoTags.add"]; named.Kind != domain.AssistantToolWrite || named.Parameters != nil {
		t.Errorf("updateVideoTags.add = %+v, want 引数を自前で持つ名前の行", named)
	}
	if _, ok := tools["deleteTag"]; !ok {
		t.Error("書き込みの行 deleteTag が道具に無い")
	}
}

// Providers refuse a tool whose function name breaks their shared rule, so every registry tool needs a model-facing
// name that fits it and turns back into the tool's own name.
func TestActionRunnerToolsHaveModelNamesThatRoundTrip(t *testing.T) {
	functionName := regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	for _, tool := range (&ActionRunner{}).Tools() {
		name := domain.AssistantModelToolName(tool.Name)
		if !functionName.MatchString(name) || domain.AssistantToolNameFromModel(name) != tool.Name {
			t.Errorf("%s: model name %q does not fit the rule or round-trip", tool.Name, name)
		}
	}
}

// A response past the bound, such as a peer streaming without end, fails the read instead of filling memory.
func TestActionRunnerRefusesAResponsePastItsBound(t *testing.T) {
	runner := &ActionRunner{api: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		chunk := make([]byte, 1<<20)
		for range capturedResponseMax>>20 + 1 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
		t.Error("the writes past the bound succeeded")
	})}

	if _, err := runner.Read(context.Background(), domain.AssistantRead{Operation: "listTags"}); err == nil {
		t.Fatal("Read succeeded, want the oversized response refused")
	}
}
