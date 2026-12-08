package executor

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/thinking"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
	log "github.com/sirupsen/logrus"
)

// Execute sends a non-streaming native request to LiteLLM Proxy and returns the response.
func (e *LiteLLMExecutor) Execute(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (resp cliproxyexecutor.Response, err error) {
	reporter := helps.NewExecutorUsageReporter(ctx, e, thinking.ParseSuffix(req.Model).ModelName, auth)
	defer reporter.TrackFailure(ctx, &err)

	path, ok := helps.LiteLLMTargetPath(opts.SourceFormat)
	if !ok {
		return resp, statusErr{code: http.StatusBadRequest, msg: fmt.Sprintf("litellm executor: unsupported source format %q", opts.SourceFormat)}
	}
	body, forceAlias, errPrepare := e.prepareNativeBody(ctx, auth, req, opts)
	if errPrepare != nil {
		return resp, errPrepare
	}
	reporter.SetTranslatedReasoningEffort(body, opts.SourceFormat.String())

	httpResp, errDo := e.doUpstream(ctx, auth, path, body, opts.Headers, reporter)
	if errDo != nil {
		return resp, errDo
	}
	defer func() {
		if errClose := httpResp.Body.Close(); errClose != nil {
			log.Errorf("litellm executor: close response body error: %v", errClose)
		}
	}()

	data, errRead := io.ReadAll(httpResp.Body)
	if errRead != nil {
		helps.RecordAPIResponseError(ctx, e.cfg, errRead)
		return resp, errRead
	}
	helps.AppendAPIResponseChunk(ctx, e.cfg, data)

	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return resp, statusErr{code: httpResp.StatusCode, msg: string(data)}
	}

	reporter.ObserveResponseModel(data)
	if opts.SourceFormat == sdktranslator.FormatClaude {
		reporter.Publish(ctx, helps.ParseClaudeUsage(data))
	} else {
		reporter.Publish(ctx, helps.ParseOpenAIUsage(data))
	}
	reporter.EnsurePublished(ctx)

	out := helps.RewriteResponseModelDoc(data, forceAlias)
	return cliproxyexecutor.Response{Payload: out, Headers: httpResp.Header.Clone()}, nil
}

// CountTokens computes local OpenAI chat token counts and returns 501 for unsupported formats.
func (e *LiteLLMExecutor) CountTokens(_ context.Context, _ *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
	if opts.SourceFormat != "" && opts.SourceFormat != sdktranslator.FormatOpenAI {
		return cliproxyexecutor.Response{}, statusErr{code: http.StatusNotImplemented, msg: fmt.Sprintf("litellm executor: count tokens not supported for %q", opts.SourceFormat)}
	}
	enc, errTokenizer := helps.TokenizerForModel(req.Model)
	if errTokenizer != nil {
		return cliproxyexecutor.Response{}, errTokenizer
	}
	count, errCount := helps.CountOpenAIChatTokens(enc, req.Payload)
	if errCount != nil {
		return cliproxyexecutor.Response{}, errCount
	}
	return cliproxyexecutor.Response{Payload: helps.BuildOpenAIUsageJSON(count)}, nil
}
