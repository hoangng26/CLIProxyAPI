package interactions

import (
	. "github.com/router-for-me/CLIProxyAPI/v8/internal/constant"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/interfaces"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/translator/translator"
)

func init() {
	translator.Register(
		Interactions,
		CommandCode,
		ConvertInteractionsRequestToCommandCode,
		interfaces.TranslateResponse{
			Stream:    ConvertCommandCodeResponseToInteractions,
			NonStream: ConvertCommandCodeResponseToInteractionsNonStream,
		},
	)
}
