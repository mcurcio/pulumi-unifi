package provider

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"

	"github.com/pulumi/pulumi/sdk/v3/go/common/util/logging"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"
	"google.golang.org/protobuf/proto"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/controller"
)

// The framework formats its failures with the request: a refusal as "http
// request failed (status: 404 Not Found): <the body>", whose official body
// names the requestPath, and a transport failure as the *url.Error of the
// request URL. Those are wire detail (docs/design/public-surface.md I2): the
// framework glue turns them into the controller client's error types, whose
// messages hold the status and the console's message only. The request goes
// to the plugin log.
var reFrameworkRefusal = regexp.MustCompile(`(?s)http request failed \(status: (\d{3})[^)]*\): (.*)$`)

// publicError is err in the provider's message form.
func publicError(err error) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		logging.V(3).Infof("unifi: %v", err)
		return controller.NewTransportError(ue.Op, ue.URL, ue)
	}
	if m := reFrameworkRefusal.FindStringSubmatch(err.Error()); m != nil {
		logging.V(3).Infof("unifi: %v", err)
		status, _ := strconv.Atoi(m[1])
		return controller.NewError("", "", status, []byte(m[2]))
	}
	return err
}

// The framework calls whose errors reach the user, in the provider's message
// form (Read and Delete are in read.go). The state they are handed is in the
// current property names first (legacy.go).

func (f *framework) Check(ctx context.Context, req *pulumirpc.CheckRequest) (*pulumirpc.CheckResponse, error) {
	if l := f.p.legacy; len(l) > 0 {
		req = proto.Clone(req).(*pulumirpc.CheckRequest)
		req.Olds = renameLegacy(req.GetOlds(), l)
	}
	resp, err := f.Provider.Check(ctx, req)
	return resp, publicError(err)
}

func (f *framework) Diff(ctx context.Context, req *pulumirpc.DiffRequest) (*pulumirpc.DiffResponse, error) {
	if l := f.p.legacy; len(l) > 0 {
		req = proto.Clone(req).(*pulumirpc.DiffRequest)
		req.Olds, req.OldInputs = renameLegacy(req.GetOlds(), l), renameLegacy(req.GetOldInputs(), l)
	}
	resp, err := f.Provider.Diff(ctx, req)
	return resp, publicError(err)
}

func (f *framework) Create(ctx context.Context, req *pulumirpc.CreateRequest) (*pulumirpc.CreateResponse, error) {
	resp, err := f.Provider.Create(ctx, req)
	return resp, publicError(err)
}

func (f *framework) Update(ctx context.Context, req *pulumirpc.UpdateRequest) (*pulumirpc.UpdateResponse, error) {
	if l := f.p.legacy; len(l) > 0 {
		req = proto.Clone(req).(*pulumirpc.UpdateRequest)
		req.Olds, req.OldInputs = renameLegacy(req.GetOlds(), l), renameLegacy(req.GetOldInputs(), l)
	}
	resp, err := f.Provider.Update(ctx, req)
	return resp, publicError(err)
}

func (f *framework) Invoke(ctx context.Context, req *pulumirpc.InvokeRequest) (*pulumirpc.InvokeResponse, error) {
	resp, err := f.Provider.Invoke(ctx, req)
	return resp, publicError(err)
}
