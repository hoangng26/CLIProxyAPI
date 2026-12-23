package registry

import "context"

var commandCodeModelsURLs = []string{
	"https://api.commandcode.ai/provider/v1/models?view=client",
}

// StartCommandCodeModelsUpdater starts a background updater that fetches the
// CommandCode model catalog immediately and refreshes it every 3 hours.
// Safe to call multiple times; only one updater runs.
func StartCommandCodeModelsUpdater(ctx context.Context) {
	commandCodeCatalogUpdater.configure(ctx, "")
}
