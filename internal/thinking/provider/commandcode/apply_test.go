package commandcode

import (
	"errors"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/thinking"
)

func TestCommandCodeApplyClampingAndClear(t *testing.T) {
	applier := NewApplier()

	cases := []struct {
		name      string
		body      string
		cfg       thinking.ThinkingConfig
		modelInfo *registry.ModelInfo
		want      string
		wantExist bool
	}{
		{
			name:      "auto maps to high",
			body:      `{"params":{"model":"m"}}`,
			cfg:       thinking.ThinkingConfig{Mode: thinking.ModeAuto},
			want:      "high",
			wantExist: true,
		},
		{
			name:      "minimal maps to low",
			body:      `{"params":{"model":"m"}}`,
			cfg:       thinking.ThinkingConfig{Mode: thinking.ModeLevel, Level: thinking.LevelMinimal},
			want:      "low",
			wantExist: true,
		},
		{
			name:      "xhigh preserved",
			body:      `{"params":{"model":"m"}}`,
			cfg:       thinking.ThinkingConfig{Mode: thinking.ModeLevel, Level: thinking.LevelXHigh},
			want:      "xhigh",
			wantExist: true,
		},
		{
			name:      "none clears params.reasoning_effort",
			body:      `{"params":{"model":"m","reasoning_effort":"high"}}`,
			cfg:       thinking.ThinkingConfig{Mode: thinking.ModeNone},
			wantExist: false,
		},
		{
			name:      "mode none ignores level and clears",
			body:      `{"params":{"model":"m","reasoning_effort":"high"}}`,
			cfg:       thinking.ThinkingConfig{Mode: thinking.ModeNone, Level: thinking.ThinkingLevel(commandCodeLevelOff)},
			wantExist: false,
		},
		{
			name:      "off level sets off",
			body:      `{"params":{"model":"m"}}`,
			cfg:       thinking.ThinkingConfig{Mode: thinking.ModeLevel, Level: thinking.ThinkingLevel(commandCodeLevelOff)},
			want:      "off",
			wantExist: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := applier.Apply([]byte(tc.body), tc.cfg, tc.modelInfo)
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			res := ojson.GetBytesNoCopy(out, "params.reasoning_effort")
			if res.Exists() != tc.wantExist {
				t.Fatalf("params.reasoning_effort exists=%v, want %v (out=%s)", res.Exists(), tc.wantExist, out)
			}
			if tc.wantExist && res.String() != tc.want {
				t.Fatalf("params.reasoning_effort = %q, want %q", res.String(), tc.want)
			}
		})
	}
}

func TestCommandCodeApplyRejectsUnsupportedLevel(t *testing.T) {
	applier := NewApplier()
	_, err := applier.Apply([]byte(`{"params":{"model":"m"}}`), thinking.ThinkingConfig{
		Mode:  thinking.ModeLevel,
		Level: thinking.ThinkingLevel("extreme"),
	}, nil)
	if err == nil {
		t.Fatal("Apply() error = nil, want ThinkingError")
	}
	var te *thinking.ThinkingError
	if !errors.As(err, &te) || te.Code != thinking.ErrLevelNotSupported {
		t.Fatalf("Apply() error = %T (%v), want ErrLevelNotSupported", err, err)
	}
}
