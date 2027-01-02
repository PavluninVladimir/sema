package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/embed"
	"github.com/PavluninVladimir/sema/server/internal/llm"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const maxModelInvocationSize = 44 << 10

var (
	errDelegatedPrivacy = errors.New("передача управления моделями: содержимое не разрешено отправлять другой станции")
	errDelegatedAudio   = errors.New("распознавание голосовых записей на другой станции недоступно")
	errDelegatedSize    = errors.New("обращение к модели превышает допустимый размер 44 КиБ")
	errDelegatedBudget  = errors.New("достигнут лимит моделей на выбранной станции")
)

type modelInvocation struct {
	Kind     string `json:"kind"`
	Model    string `json:"model"`
	Consumer string `json:"consumer,omitempty"`
	Prompt   string `json:"prompt,omitempty"`
	Class    string `json:"class,omitempty"`
	Effort   string `json:"effort,omitempty"`
	Search   bool   `json:"search,omitempty"`
	Image    []byte `json:"image,omitempty"`
	MIME     string `json:"mime,omitempty"`
}

type modelInvocationResult struct {
	Text   string `json:"text,omitempty"`
	Vector []byte `json:"vector,omitempty"`
	Error  string `json:"error,omitempty"`
}

// A delegated provider crosses the station boundary even if the configured
// model itself is trusted. Use this for selecting data to include in a prompt.
func (e *Engine) modelOutside(model string) bool {
	return model != "" && (e.modelRemote() || e.ModelIsCloud(model))
}

type modelRouteKey struct{}

func (e *Engine) pinModelRoute(ctx context.Context) context.Context {
	return context.WithValue(ctx, modelRouteKey{}, e.modelRemote())
}

// Require this station for an operation that already checks its local endpoint.
func requireStationModel(ctx context.Context) context.Context {
	return context.WithValue(ctx, modelRouteKey{}, false)
}

func (d *gate) remote() bool {
	return !d.servingInvocation && (d.delegated || d.e.modelRemote())
}

func (e *Engine) invocationClass(ctx context.Context, prompt string) string {
	class := e.PromptClass(prompt)
	var subjectClass string
	if kind, id := llm.SubjectOf(ctx); kind != "" && id > 0 {
		subjectClass, _ = e.store.ContentClass(kind, id)
	}
	for _, mark := range []string{subjectClass, llm.ClassOf(ctx)} {
		switch {
		case mark == store.ClassSecret:
			return store.ClassSecret
		case mark == store.ClassSensitive && class != store.ClassSecret:
			class = store.ClassSensitive
		}
	}
	return class
}

func (e *Engine) allowInvocation(ctx context.Context, req modelInvocation) error {
	if e.protectedProfile() || llm.LocalModelsOnly(ctx) {
		return llm.ErrLocalModelsOnly
	}
	class := e.PromptClass(req.Prompt)
	if req.Class == store.ClassSecret || class == store.ClassSecret {
		return errDelegatedPrivacy
	}
	if (req.Class != store.ClassPlain || class == store.ClassSensitive) && e.SensitiveMode() != "allow" {
		return errDelegatedPrivacy
	}
	return nil
}

func (d *gate) invoke(ctx context.Context, req modelInvocation) (string, error) {
	req.Model = d.name
	if req.Kind == "image" && llm.ClassOf(ctx) == "" {
		return "", errDelegatedPrivacy
	}
	if err := d.check(ctx, req.Prompt); err != nil {
		return "", err
	}
	resp, err := d.e.requestModelInvocation(ctx, req)
	return resp.Text, err
}

// A closed mailbox or a stored classification may be stricter than its snippet.
func (e *Engine) embedMailText(ctx context.Context, m *store.Message) ([]float32, error) {
	if e.mailboxClosedForCloud(m.Account) {
		ctx = llm.WithClass(ctx, store.ClassSecret)
	} else {
		ctx = llm.WithClass(ctx, e.ClassOfMessage(m))
	}
	return e.embedIfAllowed(ctx, embText(m.FromAddr, m.Subject, m.Snippet))
}

func (e *Engine) invokeEmbedding(ctx context.Context, prompt string) ([]float32, error) {
	ctx = llm.WithConsumer(ctx, "core:embed")
	resp, err := e.requestModelInvocation(ctx, modelInvocation{Kind: "embed", Model: e.embedder.Model, Prompt: prompt})
	if err != nil {
		return nil, err
	}
	if len(resp.Vector) == 0 || len(resp.Vector)%4 != 0 {
		return nil, errors.New("станция вернула неверный эмбеддинг")
	}
	return embed.DecodeVec(resp.Vector), nil
}

func (e *Engine) requestModelInvocation(ctx context.Context, req modelInvocation) (modelInvocationResult, error) {
	var resp modelInvocationResult
	if len(req.Prompt)+len(req.Image) > maxModelInvocationSize {
		return resp, errDelegatedSize
	}
	req.Class = e.invocationClass(ctx, req.Prompt)
	if err := e.allowInvocation(ctx, req); err != nil {
		return resp, err
	}
	req.Consumer = llm.ConsumerOf(ctx)
	req.Effort = llm.EffortOf(ctx)
	req.Search = llm.WebSearchOf(ctx)
	data, err := json.Marshal(req)
	if err != nil {
		return resp, err
	}
	if len(data) > maxModelInvocationSize {
		return resp, errDelegatedSize
	}
	if err := e.budgetCheck(ctx); err != nil {
		return resp, err
	}
	data, err = e.modelRPC(ctx, "invoke", data)
	if err != nil {
		return resp, err
	}
	if len(data) > maxModelInvocationSize || json.Unmarshal(data, &resp) != nil {
		return resp, errors.New("неверный ответ станции моделей")
	}
	switch resp.Error {
	case "":
		return resp, nil
	case "image":
		return resp, llm.ErrNoImages
	case "privacy":
		return resp, errDelegatedPrivacy
	case "local":
		return resp, llm.ErrLocalModelsOnly
	case "budget":
		return resp, errDelegatedBudget
	case "size":
		return resp, errDelegatedSize
	default:
		return resp, errors.New("модель на выбранной станции не ответила")
	}
}

func (e *Engine) serveModelInvocation(ctx context.Context, data []byte) ([]byte, error) {
	if len(data) > maxModelInvocationSize {
		return json.Marshal(modelInvocationResult{Error: "size"})
	}
	var req modelInvocation
	if json.Unmarshal(data, &req) != nil || len(req.Consumer) > 256 ||
		(req.Class != store.ClassPlain && req.Class != store.ClassSensitive) ||
		(req.Effort != "" && req.Effort != "low" && req.Effort != "medium" && req.Effort != "high") {
		return nil, errors.New("неверное обращение к модели")
	}
	if err := e.allowInvocation(ctx, req); err != nil {
		if errors.Is(err, llm.ErrLocalModelsOnly) {
			return json.Marshal(modelInvocationResult{Error: "local"})
		}
		return json.Marshal(modelInvocationResult{Error: "privacy"})
	}
	// A consumer identity supplied by another station is suitable for
	// accounting, but must never trigger pause actions against local tasks.
	consumer := req.Consumer
	if consumer == "" {
		consumer = "core"
	}
	for _, state := range e.BudgetStates() {
		if state.Exceeded && budgetMatches(state.Budget, consumer) {
			return json.Marshal(modelInvocationResult{Error: "budget"})
		}
	}
	ctx = llm.WithConsumer(ctx, consumer)
	ctx = llm.WithClass(ctx, req.Class)
	ctx = llm.WithEffort(ctx, req.Effort)
	if req.Search {
		ctx = llm.WithWebSearch(ctx)
	}
	out, err := e.runModelInvocation(ctx, req)
	if err != nil {
		// The provider can include its endpoint, credentials or input in an error.
		out = modelInvocationResult{Error: "provider"}
		if errors.Is(err, llm.ErrNoImages) {
			out.Error = "image"
		}
	}
	result, err := json.Marshal(out)
	if len(result) > maxModelInvocationSize {
		return json.Marshal(modelInvocationResult{Error: "size"})
	}
	return result, err
}

func (e *Engine) runModelInvocation(ctx context.Context, req modelInvocation) (modelInvocationResult, error) {
	var out modelInvocationResult
	if req.Kind == "embed" {
		if e.embedder == nil || e.embedder.Model != req.Model || req.Search || len(req.Image) != 0 {
			return out, errors.New("эмбеддер не назначен")
		}
		start := time.Now()
		vector, err := e.embedder.EmbedOne(e.profileModelContext(ctx), req.Prompt)
		llm.Report(ctx, req.Model, "embed", req.Prompt, "", llm.Usage{In: llm.Estimate(req.Prompt)}, start, err)
		if err == nil {
			out.Vector = embed.EncodeVec(vector)
		}
		return out, err
	}
	provider, ok := e.provider(req.Model).(*gate)
	if !ok || provider.Provider == nil {
		return out, errors.New("модель не подключена")
	}
	provider.servingInvocation = true
	var err error
	switch req.Kind {
	case "text":
		if len(req.Image) != 0 {
			return out, errors.New("неверный тип обращения к модели")
		}
		out.Text, err = provider.Complete(ctx, req.Prompt)
	case "image":
		if req.Model != e.VisionModel() || !strings.HasPrefix(req.MIME, "image/") || len(req.Image) == 0 || req.Search {
			return out, errors.New("модель не назначена на чтение картинок")
		}
		out.Text, err = provider.CompleteImage(ctx, req.Prompt, req.Image, req.MIME)
	default:
		return out, errors.New("неизвестный тип обращения к модели")
	}
	return out, err
}
