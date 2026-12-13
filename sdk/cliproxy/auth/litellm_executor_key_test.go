package auth

import (
	"context"
	"net/http"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

type liteLLMExecutorStub struct {
	id string
}

func (e *liteLLMExecutorStub) Identifier() string { return e.id }

func (e *liteLLMExecutorStub) Execute(_ context.Context, auth *Auth, _ cliproxyexecutor.Request, _ cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
	return cliproxyexecutor.Response{Payload: []byte(auth.ID)}, nil
}

func (e *liteLLMExecutorStub) ExecuteStream(context.Context, *Auth, cliproxyexecutor.Request, cliproxyexecutor.Options) (*cliproxyexecutor.StreamResult, error) {
	return nil, nil
}

func (e *liteLLMExecutorStub) Refresh(_ context.Context, auth *Auth) (*Auth, error) {
	return auth, nil
}

func (e *liteLLMExecutorStub) CountTokens(context.Context, *Auth, cliproxyexecutor.Request, cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
	return cliproxyexecutor.Response{}, nil
}

func (e *liteLLMExecutorStub) HttpRequest(context.Context, *Auth, *http.Request) (*http.Response, error) {
	return nil, nil
}

func TestExecutorKeyFromAuth_LiteLLMAndResponsesPrecedence(t *testing.T) {
	tests := []struct {
		name string
		auth *Auth
		want string
	}{
		{
			name: "litellm with compat_name and provider_key",
			auth: &Auth{
				ID:       "litellm-bng50-1",
				Provider: "litellm-hrs ai gateway - bng50",
				Label:    "HRS AI Gateway - BNG50",
				Attributes: map[string]string{
					"compat_name":  "HRS AI Gateway - BNG50",
					"provider_key": "litellm-hrs ai gateway - bng50",
				},
			},
			want: "litellm-hrs ai gateway - bng50",
		},
		{
			name: "litellm with compat_name only",
			auth: &Auth{
				ID:       "litellm-primary-1",
				Provider: "litellm-primary",
				Attributes: map[string]string{
					"compat_name": "Primary",
				},
			},
			want: "litellm-primary",
		},
		{
			name: "openai-chat-responses with responses_name and compat_name",
			auth: &Auth{
				ID:       "responses-1",
				Provider: "openai-chat-responses-primary",
				Attributes: map[string]string{
					"responses_name": "Primary",
					"compat_name":    "Primary",
				},
			},
			want: "openai-chat-responses-primary",
		},
		{
			name: "openai-compatibility with compat_name",
			auth: &Auth{
				ID:       "compat-1",
				Provider: "openai-compatibility",
				Attributes: map[string]string{
					"compat_name":  "custom",
					"provider_key": "custom",
				},
			},
			want: "openai-compatible-custom",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := executorKeyFromAuth(tc.auth); got != tc.want {
				t.Fatalf("executorKeyFromAuth() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestManagerExecute_SelectsLiteLLMAuthWithCompatName(t *testing.T) {
	const providerKey = "litellm-hrs ai gateway - bng50"
	const modelID = "claude-sonnet-4-5"

	manager := NewManager(nil, nil, nil)
	manager.RegisterExecutor(&liteLLMExecutorStub{id: providerKey})

	auth := &Auth{
		ID:       "litellm-auth-1",
		Provider: providerKey,
		Label:    "HRS AI Gateway - BNG50",
		Status:   StatusActive,
		Attributes: map[string]string{
			"auth_kind":    "apikey",
			"compat_name":  "HRS AI Gateway - BNG50",
			"provider_key": providerKey,
		},
	}

	reg := registry.GetGlobalRegistry()
	reg.RegisterClient(auth.ID, providerKey, []*registry.ModelInfo{{ID: modelID}})
	t.Cleanup(func() {
		reg.UnregisterClient(auth.ID)
	})

	if _, err := manager.Register(context.Background(), auth); err != nil {
		t.Fatalf("Register() failed: %v", err)
	}

	resp, err := manager.Execute(
		context.Background(),
		[]string{providerKey},
		cliproxyexecutor.Request{Model: modelID},
		cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatClaude},
	)
	if err != nil {
		t.Fatalf("Execute() failed: %v", err)
	}
	if string(resp.Payload) != auth.ID {
		t.Fatalf("Execute() payload = %q, want %q", string(resp.Payload), auth.ID)
	}
}
