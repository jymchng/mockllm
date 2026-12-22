package proxy

import (
	"net/http"

	"github.com/jymchng/mockllm/internal/apierrors"
)

// The recording proxy reports errors using the provider-compatible error
// envelope so existing SDKs can parse them natively.
func writeProviderError(w http.ResponseWriter, r *http.Request, provider string, err error) {
	apierrors.WriteProvider(w, r, provider, err)
}

func unknownProvider(provider string, known []string) *apierrors.Error {
	return apierrors.BadRequest(apierrors.CodeBadRequest, "unknown provider %q (configured: %v)", provider, known)
}

func notPermitted(recID, provider string) *apierrors.Error {
	return apierrors.BadRequest(apierrors.CodeBadRequest,
		"provider %q is not in the provider list of recording %s", provider, recID)
}
