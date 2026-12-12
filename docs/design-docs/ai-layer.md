# AI layer: classifier port and providers

VVMDM's features reach a model only through task-agnostic ports:
`app.Classifier` for yes/no decisions, `app.ChoiceClassifier` for ranking
options, `app.ClassifierWire` for a request and answer in the provider's own
question format, and `app.ToolChat` for a conversation in which the model calls tools. The provider behind each is an adapter chosen in `cmd/mdm`. A feature does not know which provider answers, where it runs, or
how many questions it accepts per call; a provider does not know which feature
asks or what the questions mean.

```mermaid
flowchart LR
  feature[Feature: AutoTagger] -->|domain.ClassifierRequest| port[app.Classifier]
  feature -->|domain.ClassifierChoiceRequest| cport[app.ChoiceClassifier]
  cport -.->|implemented by| ollama
  judge[Feature: VersionJudge] -->|domain.ClassifierRequest| port
  assistant[Feature: Assistant] -->|domain.ClassifierRequest| port
  assistant -->|domain.ChatRequest| tport[app.ToolChat]
  assistant -->|domain.ClassifierWireRequest| wport[app.ClassifierWire]
  port -.->|implemented by| ollama[internal/ollama.Classifier]
  wport -.->|implemented by| ollama
  tport -.->|implemented by| chat[internal/ollama.Chat]
  ollama -->|reads| settings[(ollama.* settings)]
  chat -->|reads| settings
  ollama -->|/v1/systemone| server[Ollama]
  chat -->|/api/chat with tools| server
  conn[app.OllamaConnection] --> settings
  conn -->|Check, model list, capabilities| ollama
```

## Port

The port is a request of facts, images and yes/no questions, answered with a
probability per question. It is defined in
[`internal/domain/classifier.go`](../../internal/domain/classifier.go) and
[`internal/app/classifier.go`](../../internal/app/classifier.go).

| Value | Holds |
| --- | --- |
| `ClassifierInput.Facts` | Named text clues, such as `title`, `file_name` and `folder` |
| `ClassifierInput.Images` | JPEG images, shown in order |
| `ClassifierQuestion` | A key unique in the request, and the question text in English |
| Result | A probability from 0 to 1 per answered key; unanswered keys are absent |

A request has no limit on the number of questions. The feature builds the
facts and the question wording, and turns probabilities into decisions.

`app.ChoiceClassifier` takes the same input with one English question, its
options as keyed texts and a text for none of them, and answers a probability
per option key. A provider may split the options into several questions, so
the probabilities rank options but are not independent answers and need not
sum to 1. A feature leaves it unset for a provider without it and asks yes/no
questions instead.

| Feature | Request | Document |
| --- | --- | --- |
| Auto-tagging | One question per candidate tag, after one choice over the candidates when there are more than 64; the thumbnail, 7 frames and the facts `title`, `file_name`, `folder` | [auto-tagging.md](auto-tagging.md) |
| Duplicate judging | One question; up to 4 images of frame A beside frame B and no facts; sent only once the Ollama connection is saved | [duplicate-judging.md](duplicate-judging.md) |
| Assistant review runs | One question per candidate set; as facts, the two names with their synonyms or other names and 3 titles each, or up to 10 titles and their folders of a work; no images | [assistant.md](assistant.md#review-runs-judge-candidate-sets-for-the-owner) |

## Classifier wire port

`app.ClassifierWire` takes a request in the provider's own question format
without the model: `domain.ClassifierWireRequest` holds the facts, the encoded
images and the questions, each `{ type, instructions }` under the caller's own
key. It answers the provider's JSON as it is, or an error with the provider's
error text ([`internal/app/classifier.go`](../../internal/app/classifier.go)).
The assistant's `clef` tool is its caller, so the model can ask what it needs
and read the answers itself
([assistant.md](assistant.md#images-reach-clef-or-the-model)).

The model writes the request, so it must know the format. The port's
`domain.ClassifierWireFormat` carries the tool description (what the provider
judges and how to read its answer), the question types and the description
of the questions argument; the assistant keeps the tool's name, which the panel
renders, and its argument layout of `state`, `images` and `questions`, whose
image references only the assistant reads. The Ollama adapter fills the format
with Clef's request, whose yes/no questions are `noul` questions.

| Rejected | Why |
| --- | --- |
| The classifier port for the `clef` tool | It answers probabilities for keyed questions only, and drops the rest of Clef's answer |
| The tool's description and question types in `internal/app` | They are Clef's request and answer, which only the provider knows |

## Tool-calling chat port

The tool-calling chat port takes the conversation and the tools offered to the
model, and returns either the tool calls the model asks for or its text
answer ([`internal/app/toolchat.go`](../../internal/app/toolchat.go),
[`internal/domain/chat.go`](../../internal/domain/chat.go)). The model's own
template formats the calls the way the model was trained.

| Value | Holds |
| --- | --- |
| `ChatMessage` | A role (`system`, `user`, `assistant`, `tool`), the text, encoded images, the calls an assistant message made, and the tool a `tool` message answers |
| `ToolDefinition` | A name, a description and a JSON Schema object for the arguments |
| `ChatReply` | The tool calls, each with a JSON object of arguments, or the text; a reply with calls carries no text |

Failures wrap one provider-neutral domain cause each, so the assistant and the
Ollama settings API map them without reading messages or knowing the
provider. The adapter's message names the provider.

| Cause | When |
| --- | --- |
| `ErrProviderUnreachable` | The endpoint cannot be reached |
| `ErrUnexpectedProvider` | The reply is not the configured provider's; for Ollama, not Ollama's |
| `ErrModelUnavailable` | No generation model is saved, or the provider answers an error (a missing model, for one) |
| `ErrProviderTimeout` | No answer within the time limit |

The model's
reasoning (`thinking`) is dropped in the adapter, so the owner sees only facts
from tools and the answer.

| Rejected | Why |
| --- | --- |
| One structured value per call, with a JSON schema in `format`, asking for the next tool call | A tool-calling model is trained on its own call format, and Ollama's `tools` applies it |
| A text answer on the classifier port | The classifier answers yes/no questions with probabilities, and the two calls' models and limits differ |
| The name `app.Chat` or `app.Generator` | `internal/app` already uses `Generator` for ingest's probe and thumbnail port; `ToolChat` says what the port adds |

## Ollama provider

[`internal/ollama`](../../internal/ollama) implements the classifier port and
the classifier wire port with Ollama's decision API (`POST /v1/systemone`) and a Clef
model, and the tool-calling chat port with Ollama's chat API (`POST /api/chat`)
and a chat model the owner chooses. It owns everything specific to that provider:

| Concern | Rule |
| --- | --- |
| Connection | Reads the saved URL and models (`ollama.endpoint`, `ollama.model`, `ollama.generation_model`) on every call, so a change takes effect without a restart |
| Defaults | `ollama.DefaultSettings` holds the URL and decision model used while none is saved. The store leaves an absent value empty; the adapter fills its defaults on each read, and `cmd/mdm` passes them to `app.OllamaConnection`, so the settings screen shows them |
| Wire format, decisions | Facts become the `state` object, images are base64 `images`; a yes/no question is a `noul` question, and a choice is one `choice` question whose `criteria` are the options and a `_none` option for none of them, left out of the answer |
| Wire format, classifier wire | The request's facts as `state`, `images` and `questions` as given, with the decision model and `keep_alive` added; the format the model writes describes Clef's request and its `noul` answers |
| Request bodies | `ollama.DecisionRequest` and `ollama.ChatRequest` are the one definition of the two bodies; `scripts/clefrelay` decodes them instead of keeping its own copies |
| Images | Ollama takes at most 8 images on one request; the classifier wire and each chat message tile more into one near-square grid of cells sized from the first image, at most 640 px wide, as a JPEG. The classifier port's features send no more than 8. `scripts/clefrelay` uses the same tiling for Workers AI's limit of 4 on `clef`, `clef-flash` and vision chat models; `clef-2` takes 32, so the relay passes the classifier's 8 unchanged |
| Wire format, tool chat | The messages with base64 `images`, `tool_calls` and `tool_name`, the tools as `function` entries, `stream: false` and no `options.num_ctx`: Ollama sizes the context for its host (`OLLAMA_CONTEXT_LENGTH` or its default), and after each call the `context_length` that `/api/ps` reports for the loaded model, or Ollama's documented default of 4,096, is the context the assistant fits its prompt to; before a turn's first call, `/api/ps` gives the context when the model is already loaded, and `size_vram` below `size` marks a model partly on the CPU. Sending the model's trained length made Ollama allocate a context past the GPU's memory, which runs on the CPU many times slower |
| Capabilities | `POST /api/show` lists them; `tools` and `vision` are read, and an Ollama that reports none has neither |
| Batches | 16 yes/no questions per decision call, all with the same input; answers are merged. A choice takes one call per 254 options, dealt round-robin so options next to each other in the caller's order land in different calls, since one choice of 254 options costs about 6,100 input tokens with one image. A chat call is never split or retried |
| Time | Each call times out after 10 minutes; the model stays loaded for 10 minutes after it (`keep_alive`) |
| Errors | Only the `error` text of an Ollama JSON reply is passed on; any other body is dropped |

The decision model cannot chat and a chat model cannot answer the decision
API, so the two models are separate settings.

Ollama accepts 64 questions per request, but 64 questions and a thumbnail make
about 7,400 input tokens, and Clef-flash on a 15 GB CPU machine was killed for
lack of memory. 16 questions make about 2,000 tokens with the thumbnail alone.
The images are processed again for every batch, so time per request grows with
the number of questions. On a 4-core CPU without a GPU, Clef-flash took about
100 s per thumbnail with 9 questions; the published GPU latency is under 0.2 s.

`app.OllamaConnection` saves the URL and the model and runs the connection
test, under Settings, Ollama (`/api/settings/ollama`, `/api/settings/ollama/check`).
It is separate from any feature's settings, so the connection can be set and
tested while every feature that uses it is off. The server never sends a request
to a URL from a request body; otherwise a request could make the server fetch
any reachable address and show the reply.

Testing is split by what it proves, so each failure names its cause and the
connection test does not depend on what the model is used for.

| Test | Proves | Requests | Time |
| --- | --- | --- | --- |
| Connection (Settings, Connections, Ollama) | Ollama runs at the URL, and has the decision model and, when one is saved, the generation model (a name without a tag means `:latest`), which can call tools | `GET /api/version`, `GET /api/tags`, and `POST /api/show` for a saved generation model | Seconds; no model is loaded |
| Judging (Settings, Auto-tagging, "Test judging") | The classifier port answers a question with a probability | One question through `app.Classifier` | Up to minutes, as it loads the model |

The connection test reports one of: Ollama cannot be reached, the server is not
Ollama, the decision model is missing, the generation model is missing
(`reason: generation_model_missing`), or it cannot call tools
(`reason: generation_model_without_tools`). The judging test belongs to the feature
that uses the port, so it works with whatever provider is behind it.

The two model fields are pickers filled from `GET /api/settings/ollama/models`,
which lists the names at the saved endpoint with the same two requests, adds
`tools` and `vision` from `POST /api/show` for each, and answers
`409 ollama_unreachable` (`connection` or `not_ollama`) when it cannot; a
picker also saves a typed name that is not listed. The generation model's
picker marks the models that cannot call tools and those that can see images,
and a line under it warns while the saved one cannot call tools.

`GET /api/assistant/readiness` answers whether the assistant can take a
request (`ollama_not_saved`, `generation_model_unset`,
`generation_model_without_tools`) and whether the generation model sees
images (`vision`). `app.OllamaConnection` reads a model's capabilities when the
settings are saved, by the connection test, and on readiness's first read for
an endpoint and model pair, and keeps them in memory for that pair, since
readiness is read when the app loads, after the Ollama settings are saved, and
each time the panel opens. When Ollama cannot answer then,
nothing is kept, readiness answers ready, and the request reports the
connection failure.

| Rejected | Why |
| --- | --- |
| Calling `/api/show` on every readiness read | The app reads readiness on load and each time the panel opens |
| Trying a chat call and reporting a model without tools afterwards | The owner sees the reason before sending a request |

| Setting | Default |
| --- | --- |
| Ollama URL | `http://127.0.0.1:11434` |
| Decision model | `clef-flash` (`clef` is 27B and more accurate) |
| Generation model | None; the assistant is unavailable until the owner saves one. `PUT` with an empty string clears it, and omitting it keeps the saved value |

## Image-edit provider

[`internal/comfyui`](../../internal/comfyui) is the provider for image edits.
One adapter serves both a self-hosted ComfyUI and Comfy Cloud, and keeps the
differences between them inside the package.
`internal/app` declares the interfaces it uses, and `cmd/mdm` passes the
adapter in; depguard keeps `internal/app` from importing it.

`app.ComfyUIConnection` saves the connection and runs the connection test,
under `/api/settings/comfyui` and `/api/settings/comfyui/check`. It is separate
from the thumbnail feature that uses the provider, as `app.OllamaConnection`
is separate from auto-tagging.

| Setting | Holds | Used by |
| --- | --- | --- |
| `comfyui.provider` | `self_hosted` or `cloud`; absent until the owner saves | Both |
| `comfyui.url` | The base URL, normalized as `ollama.endpoint` is | Self-hosted |
| `comfyui.api_key` | The Comfy Cloud API key | Comfy Cloud |
| `comfyui.model` | The model the edit runs: `flux2_klein_4b` or `qwen_image_edit_2511`; absent means `flux2_klein_4b` | Both |

Each provider keeps its own value when the owner switches to the other, so
switching back does not ask for the URL or the key again.

`domain.ComfyUIModel` is only the name the owner chose. `comfyui.Models`
lists the names, the default first; `cmd/mdm` passes it to
`app.ComfyUIConnection`, which rejects a name not in it and answers an absent
model as the default, while the store keeps it absent.

Each model has its own pair of bundled workflows, one without and one with
`vv:reference`, and both pairs fill the same `vv:*` nodes. Only the
instruction's input differs: `text` on FLUX.2 [klein]'s `CLIPTextEncode`,
`prompt` on Qwen-Image-Edit's `TextEncodeQwenImageEditPlus`. A run takes the
pair of the model saved when it starts.

| Model | Strength | Model files | Time per edit on Comfy Cloud |
| --- | --- | --- | --- |
| FLUX.2 [klein] 4B fp8 (default) | Removes captions most reliably | About 12 GB | 8–16 s  |
| Qwen-Image-Edit-2511 fp8mixed, Lightning 4-step LoRA | Takes the colours and mood of a reference image | About 31 GB | About 23 s, including uploads |

The Qwen-Image-Edit time was measured with one synthetic frame, and a
self-hosted ComfyUI needs a 24 GB GPU for it. The model's known weaknesses come
from the POC: it misread a Japanese instruction once, and
mosaicked a screen in the frame. The owner chooses the model in
Settings, so the default stays the one that is best at the main case.

The API key is write-only. `GET` answers `apiKeySet` and never the key, with
`Cache-Control: no-store`. A `PUT` without `apiKey` keeps the saved key, and an
empty string clears it. The key is stored as plain text: an encryption key
would sit in the same data folder, so encrypting would protect nothing from a
reader of the database.

| Connection test | Request | Unavailable when |
| --- | --- | --- |
| Self-hosted | `GET /system_stats` at the saved URL | The URL cannot be reached, or the reply is not ComfyUI's system information |
| Comfy Cloud | `GET https://cloud.comfy.org/api/jobs?limit=1` with `X-API-Key` | Comfy Cloud cannot be reached, or answers `401` or `403` to the key |

Once the provider answers, the test reads `GET /object_info` and checks the
saved model's two workflows vv bundles in
[`internal/comfyui/workflows`](../../internal/comfyui/workflows): every
`class_type` they use must exist, and every model file a loader node names must
be among that loader's options. The check answers unavailable with a `missing`
list: each model file with its folder under `models` and its download page,
then each missing node type, whose remedy is to update ComfyUI.
The embedded files are the source of truth for the workflows; the steps for an
owner are in
[comfyui-thumbnails.md](../how-to/comfyui-thumbnails.md).
`GET /api/thumbnail-edits/readiness` answers whether a connection is saved,
which is what the video page needs to enable the edit; it does not run the
test.

The test also reports when nothing is saved. Each cause has its own message,
and no message carries the body of the reply. The test does not follow
redirects, so the key is never sent to another host. As with Ollama, the server
sends requests only to the saved connection, never to a URL from a request
body.

## Adding a provider

A new provider is a new adapter package that implements
`Classify(ctx, domain.ClassifierRequest)` or
`Chat(ctx, domain.ChatRequest)`, reads its own settings, and splits
requests to its own limits. It maps its failures to the neutral causes above,
owns its default settings, model names and wire formats, and describes the
format of `app.ClassifierWire` if it offers one. `cmd/mdm` passes it to the
features in place of `internal/ollama`; no feature changes. depguard keeps
`internal/app` from importing a provider package
([.golangci.yml](../../.golangci.yml)).

Some names stay provider-specific outside the adapters on purpose: the
owner configures an Ollama and a ComfyUI connection by name, so
`domain.OllamaSettings`, `domain.ComfyUISettings`, `app.OllamaConnection`,
`app.ComfyUIConnection` and their screen API keep the provider's name, and the
assistant's `clef` tool keeps the name the panel renders.

| Rejected | Why |
| --- | --- |
| Provider defaults, model names and failure causes in `internal/domain` | Changing provider would change the domain, and a second provider would need its own copies |
| The feature passes the URL and model with each request | Every feature would read the provider's settings, and changing provider would change every feature |
| The feature splits questions to the provider's limit | The limit comes from one provider's memory use, and another provider's limit differs |
| Ollama settings and the connection test inside the auto-tagging use case | A second feature using the classifier would depend on auto-tagging |
| Test the connection by judging one question | It takes minutes while the model loads, a load timeout reads as a connection failure, and a model that cannot judge (a general chat model) always fails |
