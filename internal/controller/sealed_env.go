package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
	"github.com/degoke/geass/pkg/secretsnode"
)

const (
	sealedEnvVolume    = "geass-bin"
	sealedEnvInit      = "geass-secrets-env"
	imageStartCacheTTL = 10 * time.Minute
)

// ImageStart is an image's ENTRYPOINT and CMD.
type ImageStart struct {
	Entrypoint []string
	Cmd        []string
}

// ImageStartReader reads the start command of an image. dockerConfig is the pull secret's .dockerconfigjson, or nil.
type ImageStartReader func(ctx context.Context, image string, dockerConfig []byte) (ImageStart, error)

type cachedImageStart struct {
	start ImageStart
	at    time.Time
}

var imageStarts sync.Map

// readImageStart reads an image's config from its registry. A digest never changes, so it is kept; a tag is read again
// after imageStartCacheTTL.
func readImageStart(ctx context.Context, image string, dockerConfig []byte) (ImageStart, error) {
	if cached, ok := imageStarts.Load(image); ok {
		entry := cached.(cachedImageStart)
		if strings.Contains(image, "@sha256:") || time.Since(entry.at) < imageStartCacheTTL {
			return entry.start, nil
		}
	}
	var opts []name.Option
	if host, _, _ := strings.Cut(image, "/"); strings.Contains(host, ".svc") || strings.HasPrefix(host, "localhost") {
		opts = append(opts, name.Insecure)
	}
	ref, err := name.ParseReference(image, opts...)
	if err != nil {
		return ImageStart{}, err
	}
	auth, err := registryAuth(dockerConfig, ref.Context().RegistryStr())
	if err != nil {
		return ImageStart{}, err
	}
	img, err := remote.Image(ref, remote.WithContext(ctx), remote.WithAuth(auth))
	if err != nil {
		return ImageStart{}, err
	}
	config, err := img.ConfigFile()
	if err != nil {
		return ImageStart{}, err
	}
	start := ImageStart{Entrypoint: config.Config.Entrypoint, Cmd: config.Config.Cmd}
	imageStarts.Store(image, cachedImageStart{start: start, at: time.Now()})
	return start, nil
}

// registryAuth is the login for registry in a .dockerconfigjson, or anonymous.
func registryAuth(dockerConfig []byte, registry string) (authn.Authenticator, error) {
	if len(dockerConfig) == 0 {
		return authn.Anonymous, nil
	}
	var config struct {
		Auths map[string]authn.AuthConfig `json:"auths"`
	}
	if err := json.Unmarshal(dockerConfig, &config); err != nil {
		return nil, fmt.Errorf("read the registry login: %w", err)
	}
	for host, login := range config.Auths {
		host = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(host, "https://"), "http://"), "/")
		if host == registry || (registry == name.DefaultRegistry && (host == "docker.io" || strings.HasPrefix(host, "index.docker.io"))) {
			return authn.FromConfig(login), nil
		}
	}
	return authn.Anonymous, nil
}

// loadSealedSecretsIntoEnv starts the app through the secrets agent, which sets each sealed secret in /secrets as an
// environment variable before it runs the app's own command. The agent's binary is copied in by an init container from
// the agent's image, which every customer server already has.
func (r *GeassAppReconciler) loadSealedSecretsIntoEnv(ctx context.Context, app *geassv1alpha1.GeassApp, wsNS string, spec *corev1.PodSpec) error {
	var agent appsv1.DaemonSet
	if err := r.Get(ctx, types.NamespacedName{Namespace: platform.SystemNamespace, Name: secretsNodeName}, &agent); err != nil {
		return fmt.Errorf("find the secrets agent: %w", err)
	}
	if len(agent.Spec.Template.Spec.Containers) == 0 {
		return errors.New("the secrets agent has no container")
	}
	container := &spec.Containers[0]
	command, args := container.Command, container.Args
	if len(command) == 0 {
		var dockerConfig []byte
		if len(spec.ImagePullSecrets) > 0 {
			var pull corev1.Secret
			if err := r.Get(ctx, types.NamespacedName{Namespace: wsNS, Name: spec.ImagePullSecrets[0].Name}, &pull); err == nil {
				dockerConfig = pull.Data[corev1.DockerConfigJsonKey]
			}
		}
		read := r.ImageStart
		if read == nil {
			read = readImageStart
		}
		start, err := read(ctx, container.Image, dockerConfig)
		if err != nil {
			return fmt.Errorf("%s %s. To skip this, set Command under Settings: %w", platform.MessageImageStartUnknown, container.Image, err)
		}
		command = start.Entrypoint
		if len(args) == 0 {
			args = start.Cmd
		}
	}
	if len(command) == 0 && len(args) == 0 {
		return fmt.Errorf("%s %s: it has no ENTRYPOINT or CMD", platform.MessageImageStartUnknown, container.Image)
	}
	container.Command = append([]string{secretsnode.ExecBinary, secretsnode.ExecCommand, "--"}, command...)
	container.Args = args
	container.VolumeMounts = append(container.VolumeMounts, corev1.VolumeMount{Name: sealedEnvVolume, MountPath: secretsnode.ExecDir, ReadOnly: true})
	spec.Volumes = append(spec.Volumes, corev1.Volume{Name: sealedEnvVolume, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}})
	spec.InitContainers = append(spec.InitContainers, corev1.Container{
		Name:            sealedEnvInit,
		Image:           agent.Spec.Template.Spec.Containers[0].Image,
		Command:         []string{"/geass-secrets", secretsnode.InstallExecCommand, secretsnode.ExecDir},
		VolumeMounts:    []corev1.VolumeMount{{Name: sealedEnvVolume, MountPath: secretsnode.ExecDir}},
		Resources:       forwarderResources(),
		SecurityContext: forwarderSecurityContext(),
	})
	return nil
}
