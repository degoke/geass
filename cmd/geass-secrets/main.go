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

	"github.com/degoke/geass/pkg/secretsnode"
)

func main() {
	opts := zap.Options{}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))
	if err := run(ctrl.SetupSignalHandler(), ctrl.GetConfigOrDie()); err != nil {
		ctrl.Log.Error(err, "Failed to run the secrets agent")
		os.Exit(1)
	}
}

func run(ctx context.Context, restConfig *rest.Config) error {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		return err
	}
	c, err := client.New(restConfig, client.Options{Scheme: scheme})
	if err != nil {
		return err
	}
	node := os.Getenv("NODE_NAME")
	if node == "" {
		return errors.New("NODE_NAME is not set")
	}
	agent := &secretsnode.Agent{Client: c, Node: node, Dir: secretsnode.KeyDir}
	errs := make(chan error, 2)
	go func() { errs <- agent.Run(ctx) }()
	go func() { errs <- (&secretsnode.Provider{Key: agent.Key}).Serve(ctx, secretsnode.ProviderSocket) }()
	return <-errs
}
