package executor

import (
	"context"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/thinking"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

func (e *LiteLLMExecutor) prepareNativeBody(_ context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) ([]byte, string, error) {
	requestedModel := helps.PayloadRequestedModel(opts, req.Model)
	upstreamModel, forceAlias := resolveLiteLLMModelMapping(e.cfg, auth, requestedModel)
	if upstreamModel == "" {
		upstreamModel = thinking.ParseSuffix(req.Model).ModelName
	}

	doc := ojson.NewDoc(req.Payload)
	if upstreamModel != "" && doc.Get("model").Exists() {
		if errSet := doc.Set("model", upstreamModel); errSet != nil {
			return nil, "", errSet
		}
	}

	formatName := opts.SourceFormat.String()
	if errThinking := helps.ApplyRequestThinkingDoc(doc, req, opts, formatName, formatName, e.Identifier()); errThinking != nil {
		return nil, "", errThinking
	}

	original := opts.OriginalRequest
	if len(original) == 0 {
		original = req.Payload
	}
	helps.ApplyPayloadConfigWithRequestDoc(
		e.cfg,
		thinking.ParseSuffix(req.Model).ModelName,
		formatName,
		formatName,
		"",
		doc,
		original,
		requestedModel,
		helps.PayloadRequestPath(opts),
		opts.Headers,
	)

	return doc.Bytes(), forceAlias, nil
}

func resolveLiteLLMModelMapping(cfg *config.Config, auth *cliproxyauth.Auth, requested string) (upstream string, forceAlias string) {
	if cfg == nil || auth == nil {
		return "", ""
	}
	compatName := ""
	if auth.Attributes != nil {
		compatName = strings.TrimSpace(auth.Attributes["compat_name"])
	}
	normalizedReq := strings.TrimSpace(thinking.ParseSuffix(requested).ModelName)
	for i := range cfg.LiteLLM {
		group := &cfg.LiteLLM[i]
		if group.Disabled {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(group.Name), compatName) &&
			!strings.EqualFold(util.LiteLLMProviderKey(group.Name), auth.Provider) {
			continue
		}
		candidate := normalizedReq
		if prefix := strings.TrimSpace(group.Prefix); prefix != "" {
			prefixWithSlash := prefix + "/"
			if len(candidate) > len(prefixWithSlash) && strings.EqualFold(candidate[:len(prefixWithSlash)], prefixWithSlash) {
				candidate = strings.TrimSpace(candidate[len(prefixWithSlash):])
			}
		}
		for _, model := range group.Models {
			name := strings.TrimSpace(model.Name)
			alias := strings.TrimSpace(model.Alias)
			if alias == "" {
				alias = name
			}
			if strings.EqualFold(alias, candidate) || strings.EqualFold(name, candidate) {
				if model.ForceMapping {
					return name, alias
				}
				return name, ""
			}
		}
	}
	return "", ""
}
