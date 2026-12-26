package secretsnode

import (
	"context"
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"google.golang.org/grpc"

	"github.com/degoke/geass/pkg/sealed"
	provider "github.com/degoke/geass/pkg/secretsnode/csiprovider"
)

// ObjectsParameter is the SecretProviderClass parameter with the sealed values: a JSON object of file name to value.
const ObjectsParameter = "objects"

// Provider is the Secrets Store CSI Driver provider: it opens a pod's sealed values with the server's key.
type Provider struct {
	provider.UnimplementedCSIDriverProviderServer
	Key func() *ecdh.PrivateKey
}

func (p *Provider) Version(context.Context, *provider.VersionRequest) (*provider.VersionResponse, error) {
	return &provider.VersionResponse{Version: "v1alpha1", RuntimeName: ProviderName, RuntimeVersion: "1.0.0"}, nil
}

func (p *Provider) Mount(_ context.Context, req *provider.MountRequest) (*provider.MountResponse, error) {
	key := p.Key()
	if key == nil {
		return nil, errors.New("this server does not have the secrets key yet")
	}
	var attributes map[string]string
	if err := json.Unmarshal([]byte(req.GetAttributes()), &attributes); err != nil {
		return nil, fmt.Errorf("read the SecretProviderClass parameters: %w", err)
	}
	var objects map[string]string
	if err := json.Unmarshal([]byte(attributes[ObjectsParameter]), &objects); err != nil {
		return nil, fmt.Errorf("read the sealed values: %w", err)
	}
	mode := int32(0o644)
	if req.GetPermission() != "" {
		if parsed, err := strconv.ParseInt(req.GetPermission(), 10, 32); err == nil {
			mode = int32(parsed)
		}
	}
	response := &provider.MountResponse{}
	for name, value := range objects {
		if name == "" || strings.ContainsAny(name, "/\\") || strings.HasPrefix(name, "..") {
			return nil, fmt.Errorf("%q is not a file name", name)
		}
		plaintext, err := sealed.Open(key, value)
		if err != nil {
			return nil, fmt.Errorf("open %s: %w", name, err)
		}
		sum := sha256.Sum256([]byte(value))
		response.Files = append(response.Files, &provider.File{Path: name, Mode: mode, Contents: plaintext})
		response.ObjectVersion = append(response.ObjectVersion, &provider.ObjectVersion{Id: name, Version: hex.EncodeToString(sum[:8])})
	}
	return response, nil
}

// Serve answers the CSI driver on a Unix socket in its providers directory.
func (p *Provider) Serve(ctx context.Context, socket string) error {
	_ = os.Remove(socket)
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	server := grpc.NewServer()
	provider.RegisterCSIDriverProviderServer(server, p)
	go func() {
		<-ctx.Done()
		server.GracefulStop()
	}()
	return server.Serve(listener)
}
