package dispatch

import (
	"errors"
	"regexp"
	"strings"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/util/logging"
)

// Every error a resource or function call returns names the operation and
// the public token, then the console's answer ("create dns:ARecord: HTTP
// 400: ..."), never a backend, a wire path or a URL version (docs/design/
// public-surface.md I2, §5.1). The layers below already word their errors so;
// the request that failed goes to the plugin log (logging.V(3)), and a last
// scrub removes any URL or API path a message still carries (a console body
// that quotes its own request path, say).

// requester is an error that carries the request it failed on (the
// controller client's and the bindings' error types).
type requester interface{ Request() string }

var (
	reURL         = regexp.MustCompile(`"?https?://[^\s"']+"?`)
	reRequestPath = regexp.MustCompile(`,?\s*"requestPath"\s*:\s*"[^"]*"`)
	reAPIPath     = regexp.MustCompile(`(/proxy/network|/integration/v\d|/v\d+/api/|/api/s/)[^\s"',)]*`)
)

// callError is a call's error in the public form; it unwraps to the cause.
type callError struct {
	msg   string
	cause error
}

func (e *callError) Error() string { return e.msg }
func (e *callError) Unwrap() error { return e.cause }

// failed returns err as verb's error for the kind the URN or token names.
func failed(verb, token string, err error) error {
	if err == nil {
		return nil
	}
	var ce *callError
	if errors.As(err, &ce) {
		return err
	}
	var rq requester
	if errors.As(err, &rq) {
		logging.V(3).Infof("unifi: %s %s: %s: %v", verb, token, rq.Request(), err)
	} else {
		logging.V(3).Infof("unifi: %s %s: %v", verb, token, err)
	}
	return &callError{msg: verb + " " + publicName(token) + ": " + Scrub(err.Error()), cause: err}
}

// failedURN is failed for the resource a URN names.
func failedURN(verb, urn string, err error) error {
	if err == nil {
		return nil
	}
	return failed(verb, string(resource.URN(urn).Type()), err)
}

// publicName is a token without the package ("dns:ARecord").
func publicName(token string) string {
	if rest, ok := strings.CutPrefix(token, "unifi:"); ok {
		return rest
	}
	return token
}

// Scrub removes URLs, request paths and API paths from a message.
func Scrub(msg string) string {
	msg = reURL.ReplaceAllString(msg, "the console")
	msg = reRequestPath.ReplaceAllString(msg, "")
	return reAPIPath.ReplaceAllString(msg, "")
}
