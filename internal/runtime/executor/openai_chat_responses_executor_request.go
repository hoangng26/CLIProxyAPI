package executor

import (
	"bytes"
	"context"
	"net/http"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/google/uuid"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/thinking"
	codexclaude "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/codex/claude"
	codexgemini "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/codex/gemini"
	codexinteractions "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/codex/interactions"
	codexchat "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/codex/openai/chat-completions"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

type preparedOpenAIChatResponsesRequest struct {
	applyPatch      *helps.ApplyPatchResponsesState
	baseModel       string
	from            sdktranslator.Format
	responseFormat  sdktranslator.Format
	to              sdktranslator.Format
	originalPayload []byte
	body            []byte
}

func (e *OpenAIChatResponsesExecutor) prepareRequestDoc(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options, stream bool) (*preparedOpenAIChatResponsesRequest, error) {
	return e.prepareRequestDocWithTransform(ctx, auth, req, opts, stream, nil, nil)
}

func (e *OpenAIChatResponsesExecutor) prepareRequestDocWithTransform(
	ctx context.Context,
	auth *cliproxyauth.Auth,
	req cliproxyexecutor.Request,
	opts cliproxyexecutor.Options,
	stream bool,
	beforeFinalize func(doc *ojson.Doc),
	afterFinalize func(doc *ojson.Doc),
) (*preparedOpenAIChatResponsesRequest, error) {
	baseModel := thinking.ParseSuffix(req.Model).ModelName
	from := opts.SourceFormat
	responseFormat := cliproxyexecutor.ResponseFormatOrSource(opts)
	to := sdktranslator.FormatCodex

	originalPayloadSource := req.Payload
	if len(opts.OriginalRequest) > 0 {
		originalPayloadSource = opts.OriginalRequest
	}
	originalPayload := bytes.Clone(originalPayloadSource)
	workingPayload := bytes.Clone(req.Payload)

	isCompat := helps.APIKeyModelIsCompat(req)
	targetModel := resolveResponsesSignatureTargetModel(baseModel, req, opts)

	originalTranslated, translated, updatesChanged, err := translateOpenAIChatResponsesPair(ctx, opts.Headers, from, to, targetModel, originalPayload, workingPayload, stream, isCompat)
	if err != nil {
		return nil, err
	}
	originalTranslated = helps.SetStringIfDifferent(originalTranslated, "model", baseModel)

	doc := ojson.NewDoc(translated)
	helps.SetStringIfDifferentDoc(doc, "model", baseModel)
	helps.SetBoolIfDifferentDoc(doc, "stream", stream)

	if err = helps.ApplyRequestThinkingDoc(doc, req, opts, from.String(), to.String(), e.Identifier(), updatesChanged); err != nil {
		return nil, err
	}

	applyPatch := helps.NewApplyPatchResponsesState(from, originalPayload, originalTranslated)
	if errNormalizePatch := helps.NormalizeApplyPatchResponsesRequestDoc(doc, originalPayload); errNormalizePatch != nil {
		return nil, errNormalizePatch
	}
	helps.RewriteCodexMultiAgentV2InputDoc(doc, ctx, opts.Headers, e.cfg)
	helps.PromoteResponsesAdditionalToolsDoc(doc)

	group := e.resolveGroupConfig(auth, req)
	if errCache := e.applyPromptCacheKeyDoc(ctx, group, from, baseModel, req, opts, doc); errCache != nil {
		return nil, errCache
	}
	if beforeFinalize != nil {
		beforeFinalize(doc)
	}

	// Finalize payload rules once as the final semantic barrier before serialization.
	finalizePayload := helps.NewPayloadFinalizer(e.cfg, e.Identifier(), baseModel, to.String(), "", originalTranslated, req, opts, auth)
	helps.FinalizePayloadDoc(helps.WithPayloadFinalizer(ctx, finalizePayload), doc)

	if afterFinalize != nil {
		afterFinalize(doc)
	}

	return &preparedOpenAIChatResponsesRequest{
		applyPatch:      applyPatch,
		baseModel:       baseModel,
		from:            from,
		responseFormat:  responseFormat,
		to:              to,
		originalPayload: originalPayload,
		body:            doc.Bytes(),
	}, nil
}

func translateOpenAIChatResponsesPair(ctx context.Context, headers http.Header, from, to sdktranslator.Format, model string, originalPayload, requestPayload []byte, stream, isCompat bool) ([]byte, []byte, bool, error) {
	if bytes.Equal(originalPayload, requestPayload) {
		body, changed, err := translateOpenAIChatResponsesSingle(ctx, headers, from, to, model, requestPayload, stream, isCompat)
		if err != nil {
			return nil, nil, false, err
		}
		return bytes.Clone(body), body, changed, nil
	}
	originalTranslated, _, _ := translateOpenAIChatResponsesSingle(ctx, headers, from, to, model, originalPayload, stream, isCompat)
	body, changed, err := translateOpenAIChatResponsesSingle(ctx, headers, from, to, model, requestPayload, stream, isCompat)
	return originalTranslated, body, changed, err
}

func translateOpenAIChatResponsesSingle(ctx context.Context, headers http.Header, from, to sdktranslator.Format, model string, payload []byte, stream, isCompat bool) ([]byte, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if helps.IsCodexUserAgent(headers) {
		payload = helps.NormalizeCodexToolIntegerTypes(payload, headers)
	}
	summaryConfig := thinking.ExtractTranslatedSummaryConfig(payload, from.String(), to.String())

	var translated []byte
	var err error
	switch from {
	case sdktranslator.FormatOpenAI:
		translated, err = codexchat.ConvertOpenAIRequestToResponses(model, payload, stream)
	case sdktranslator.FormatClaude:
		if isCompat {
			translated, err = codexclaude.ConvertClaudeRequestToResponsesWithCompat(model, payload, stream)
		} else {
			translated, err = codexclaude.ConvertClaudeRequestToResponses(model, payload, stream)
		}
	case sdktranslator.FormatOpenAIResponse:
		if len(bytes.TrimSpace(payload)) == 0 {
			translated = []byte("{}")
		} else {
			translated = bytes.Clone(payload)
		}
	case sdktranslator.FormatGemini:
		translated, err = codexgemini.ConvertGeminiRequestToCodex(model, payload, stream)
	case sdktranslator.FormatInteractions:
		translated, err = codexinteractions.ConvertInteractionsRequestToCodex(model, payload, stream)
	default:
		env := sdktranslator.TranslateRequestEnvelope(ctx, from, to, sdktranslator.RequestEnvelope{
			Format: from,
			Model:  model,
			Stream: stream,
			Body:   payload,
		})
		return env.Body, env.ConfigurationUpdatesChanged, env.Err
	}
	if err != nil {
		return nil, false, err
	}

	translated = thinking.ApplySummaryConfigForModel(translated, to.String(), model, summaryConfig)
	updatesChanged := false
	if sdktranslator.Default().HasPluginHooks() {
		before := extractResponsesConfigUpdates(translated)
		translated = sdktranslator.Default().NormalizeRequest(ctx, from, to, model, translated, stream)
		after := extractResponsesConfigUpdates(translated)
		updatesChanged = !equalStringSlices(before, after)
	}
	return translated, updatesChanged, nil
}

func extractResponsesConfigUpdates(body []byte) []string {
	input := ojson.GetBytesNoCopy(body, "input")
	if !input.IsArray() {
		return nil
	}
	var updates []string
	input.ForEach(func(_, item ojson.Result) bool {
		if item.Get("type").String() == "configuration_update" {
			updates = append(updates, strings.Clone(item.Raw))
		}
		return true
	})
	return updates
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (e *OpenAIChatResponsesExecutor) applyPromptCacheKeyDoc(ctx context.Context, group *config.OpenAIChatResponses, from sdktranslator.Format, baseModel string, req cliproxyexecutor.Request, opts cliproxyexecutor.Options, doc *ojson.Doc) error {
	if doc == nil || group == nil || !group.SupportPromptCacheKey {
		return nil
	}

	for _, payload := range [][]byte{req.Payload, opts.OriginalRequest} {
		if promptCacheKey := strings.TrimSpace(ojson.GetBytesNoCopy(payload, "prompt_cache_key").String()); promptCacheKey != "" {
			helps.SetStringIfDifferentDoc(doc, "prompt_cache_key", promptCacheKey)
			return nil
		}
	}
	if promptCacheKey := strings.TrimSpace(doc.Get("prompt_cache_key").String()); promptCacheKey != "" {
		helps.SetStringIfDifferentDoc(doc, "prompt_cache_key", promptCacheKey)
		return nil
	}

	modelName := strings.TrimSpace(doc.Get("model").String())
	if modelName == "" {
		modelName = baseModel
	}
	if sourceFormatEqual(from, sdktranslator.FormatClaude) {
		cached, ok, errCache := helps.ClaudeCodePromptCache(ctx, modelName, req.Payload, opts.Headers)
		if errCache != nil {
			return errCache
		}
		if ok {
			helps.SetStringIfDifferentDoc(doc, "prompt_cache_key", cached.ID)
			return nil
		}
	}

	sessionID := helps.ProviderSessionUUID(e.Identifier(), opts.Metadata, req.Metadata)
	if sessionID == "" {
		return nil
	}
	provider := strings.TrimSpace(e.Identifier())
	if provider == "" {
		provider = strings.TrimSpace(group.Name)
	}
	identity := strings.Join([]string{
		"cli-proxy-api:openai-chat-responses:prompt-cache",
		strings.ToLower(provider),
		strings.ToLower(modelName),
		strings.ToLower(strings.TrimSpace(from.String())),
		sessionID,
	}, "\x00")
	promptCacheKey := uuid.NewSHA1(uuid.NameSpaceOID, []byte(identity)).String()
	helps.SetStringIfDifferentDoc(doc, "prompt_cache_key", promptCacheKey)
	return nil
}
