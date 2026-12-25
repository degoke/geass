// Command geass-secrets is the secrets agent on each server of a customer cluster. It keeps the server's private key
// and opens sealed secrets for the Secrets Store CSI Driver. It is its own image so that servers pull only this.
package main

import (
	"context"
	"errors"
	"flag"
	"os"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	"github.com/degoke/geass/internal/netcheck"
	"github.com/degoke/geass/pkg/secretsnode"
	"github.com/degoke/geass/pkg/servernet"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "netcheck":
			// A hosted cluster's nodes have this image and not the operator's, so the network policy check runs it.
			os.Exit(netcheck.Run(os.Args[2:], os.Stdout, os.Stderr))
		case servernet.AgentCommand:
			ctrl.SetLogger(zap.New())
			exitOn(runNetwork(ctrl.SetupSignalHandler(), ctrl.GetConfigOrDie()))
			return
		case secretsnode.InstallExecCommand:
			exitOn(secretsnode.InstallExec(argOr(2, secretsnode.ExecDir)))
			return
		case secretsnode.ExecCommand:
			argv := os.Args[2:]
			if len(argv) > 0 && argv[0] == "--" {
				argv = argv[1:]
			}
			exitOn(secretsnode.Exec(argOr(-1, "/secrets"), argv))
			return
		}
	}
	opts := zap.Options{}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))
	if err := run(ctrl.SetupSignalHandler(), ctrl.GetConfigOrDie()); err != nil {
		ctrl.Log.Error(err, "Failed to run the secrets agent")
		os.Exit(1)
	}
}

func argOr(i int, fallback string) string {
	if i < 0 || i >= len(os.Args) {
		if dir := os.Getenv("GEASS_SECRETS_DIR"); i < 0 && dir != "" {
			return dir
		}
		return fallback
	}
	return os.Args[i]
}

func exitOn(err error) {
	if err != nil {
		_, _ = os.Stderr.WriteString("geass-secrets: " + err.Error() + "\n")
		os.Exit(1)
	}
}

func nodeClient(restConfig *rest.Config) (client.Client, string, error) {
	node := os.Getenv("NODE_NAME")
	if node == "" {
		return nil, "", errors.New("NODE_NAME is not set")
	}
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		return nil, "", err
	}
	c, err := client.New(restConfig, client.Options{Scheme: scheme})
	return c, node, err
}

func runNetwork(ctx context.Context, restConfig *rest.Config) error {
	c, node, err := nodeClient(restConfig)
	if err != nil {
		return err
	}
	kernel, err := servernet.NewKernel()
	if err != nil {
		return err
	}
	return (&servernet.Agent{Client: c, Node: node, WG: kernel}).Run(ctx)
}

func run(ctx context.Context, restConfig *rest.Config) error {
	c, node, err := nodeClient(restConfig)
	if err != nil {
		return err
	}
	agent := &secretsnode.Agent{Client: c, Node: node, Dir: secretsnode.KeyDir}
	errs := make(chan error, 2)
	go func() { errs <- agent.Run(ctx) }()
	go func() { errs <- (&secretsnode.Provider{Key: agent.Key}).Serve(ctx, secretsnode.ProviderSocket) }()
	return <-errs
}
