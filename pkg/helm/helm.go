package helm

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/kube"
	"helm.sh/helm/v3/pkg/registry"
	"helm.sh/helm/v3/pkg/release"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"sigs.k8s.io/yaml"

	"github.com/containers/kubernetes-mcp-server/pkg/klogutil"
)

type Kubernetes interface {
	genericclioptions.RESTClientGetter
	NamespaceOrDefault(namespace string) string
}

type Helm struct {
	kubernetes Kubernetes
	config     *Config
}

// NewHelm creates a new Helm instance
func NewHelm(kubernetes Kubernetes, config *Config) *Helm {
	return &Helm{kubernetes: kubernetes, config: config}
}

func (h *Helm) Install(ctx context.Context, chart string, values map[string]interface{}, name string, namespace string) (string, error) {
	if err := validateChartReference(chart, h.config); err != nil {
		return "", err
	}
	cfg, err := h.newAction(ctx, h.kubernetes.NamespaceOrDefault(namespace), false)
	if err != nil {
		return "", err
	}
	install := action.NewInstall(cfg)
	if name == "" {
		install.GenerateName = true
		install.ReleaseName, _, _ = install.NameAndChart([]string{chart})
	} else {
		install.ReleaseName = name
	}
	install.Namespace = h.kubernetes.NamespaceOrDefault(namespace)
	install.Wait = true
	install.Timeout = 5 * time.Minute
	install.DryRun = false

	chartRequested, err := install.LocateChart(chart, cli.New())
	if err != nil {
		return "", err
	}
	chartLoaded, err := loader.Load(chartRequested)
	if err != nil {
		return "", err
	}

	installedRelease, err := install.RunWithContext(ctx, chartLoaded, values)
	if err != nil {
		return "", err
	}
	ret, err := yaml.Marshal(simplify(installedRelease))
	if err != nil {
		return "", err
	}
	return string(ret), nil
}

// List lists releases for the specified namespace, or across namespaces when allNamespaces is set.
// limit and offset page the releases returned after Helm has loaded them. Zero limit returns every loaded release.
func (h *Helm) List(ctx context.Context, namespace string, allNamespaces bool, limit, offset int) (string, error) {
	cfg, err := h.newAction(ctx, namespace, allNamespaces)
	if err != nil {
		return "", err
	}
	list := action.NewList(cfg)
	list.AllNamespaces = allNamespaces
	list.Limit = limit
	list.Offset = offset
	releases, err := list.Run()
	if err != nil {
		return "", err
	} else if len(releases) == 0 {
		return "No Helm releases found", nil
	}
	ret, err := yaml.Marshal(simplify(releases...))
	if err != nil {
		return "", err
	}
	out := string(ret)
	if note := helmPageNote(limit, offset, len(releases)); note != "" {
		if !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += note
	}
	return out, nil
}

// helmPageNote tells the caller the next offset when this page is full.
func helmPageNote(limit, offset, count int) string {
	if limit > 0 && count == limit {
		return fmt.Sprintf("# More releases are available. Call again with the same limit and offset=%d.\n", int64(offset)+int64(limit))
	}
	return ""
}

func (h *Helm) Uninstall(ctx context.Context, name string, namespace string) (string, error) {
	cfg, err := h.newAction(ctx, h.kubernetes.NamespaceOrDefault(namespace), false)
	if err != nil {
		return "", err
	}
	uninstall := action.NewUninstall(cfg)
	uninstall.IgnoreNotFound = true
	uninstall.Wait = true
	uninstall.Timeout = 5 * time.Minute
	uninstalledRelease, err := uninstall.Run(name)
	if uninstalledRelease == nil && err == nil {
		return fmt.Sprintf("Release %s not found", name), nil
	} else if err != nil {
		return "", err
	}
	return fmt.Sprintf("Uninstalled release %s %s", uninstalledRelease.Release.Name, uninstalledRelease.Info), nil
}

// Upgrade upgrades an existing release to the given chart. With reuseValues the
// release's user-supplied values are kept and values are merged over them, on
// top of the new chart's defaults (helm upgrade --reset-then-reuse-values
// --set ...). Plain --reuse-values is deliberately not used: it also keeps the
// old chart's defaults, which pins e.g. image tags to the previous chart
// version. Without reuseValues the values replace the user-supplied ones, on
// top of the chart defaults.
func (h *Helm) Upgrade(ctx context.Context, name string, chart string, version string, values map[string]interface{}, namespace string, reuseValues bool) (string, error) {
	if err := validateChartReference(chart, h.config); err != nil {
		return "", err
	}
	cfg, err := h.newAction(ctx, h.kubernetes.NamespaceOrDefault(namespace), false)
	if err != nil {
		return "", err
	}
	upgrade := action.NewUpgrade(cfg)
	upgrade.Namespace = h.kubernetes.NamespaceOrDefault(namespace)
	upgrade.Version = version
	upgrade.ResetThenReuseValues = reuseValues
	upgrade.ResetValues = !reuseValues
	upgrade.Wait = true
	upgrade.Timeout = 5 * time.Minute

	chartRequested, err := upgrade.LocateChart(chart, cli.New())
	if err != nil {
		return "", err
	}
	chartLoaded, err := loader.Load(chartRequested)
	if err != nil {
		return "", err
	}

	upgradedRelease, err := upgrade.RunWithContext(ctx, name, chartLoaded, values)
	if err != nil {
		return "", err
	}
	ret, err := yaml.Marshal(simplify(upgradedRelease))
	if err != nil {
		return "", err
	}
	return string(ret), nil
}

// Rollback rolls a release back to revision, or to the previous revision when
// revision is 0.
func (h *Helm) Rollback(ctx context.Context, name string, revision int, namespace string) (string, error) {
	cfg, err := h.newAction(ctx, h.kubernetes.NamespaceOrDefault(namespace), false)
	if err != nil {
		return "", err
	}
	rollback := action.NewRollback(cfg)
	rollback.Version = revision
	rollback.Wait = true
	rollback.Timeout = 5 * time.Minute
	if err := rollback.Run(name); err != nil {
		return "", err
	}
	current, err := action.NewStatus(cfg).Run(name)
	if err != nil {
		return "", err
	}
	ret, err := yaml.Marshal(simplify(current))
	if err != nil {
		return "", err
	}
	return string(ret), nil
}

// History lists the revisions of a release, oldest first, at most max of the
// most recent ones (all when max is 0).
func (h *Helm) History(ctx context.Context, name string, namespace string, max int) (string, error) {
	cfg, err := h.newAction(ctx, h.kubernetes.NamespaceOrDefault(namespace), false)
	if err != nil {
		return "", err
	}
	releases, err := action.NewHistory(cfg).Run(name)
	if err != nil {
		return "", err
	}
	if len(releases) == 0 {
		return fmt.Sprintf("Release %s not found", name), nil
	}
	// action.History.Max is only applied by the helm CLI, not by Run.
	sort.Slice(releases, func(i, j int) bool { return releases[i].Version < releases[j].Version })
	if max > 0 && len(releases) > max {
		releases = releases[len(releases)-max:]
	}
	ret, err := yaml.Marshal(simplifyHistory(releases...))
	if err != nil {
		return "", err
	}
	return string(ret), nil
}

func (h *Helm) newAction(ctx context.Context, namespace string, allNamespaces bool) (*action.Configuration, error) {
	storageDriver := ""
	if h.config != nil {
		storageDriver = h.config.StorageDriver
	}
	cfg := new(action.Configuration)
	applicableNamespace := ""
	if !allNamespaces {
		applicableNamespace = h.kubernetes.NamespaceOrDefault(namespace)
	}
	registryClient, err := registry.NewClient()
	if err != nil {
		return nil, err
	}
	cfg.RegistryClient = registryClient
	logger := klogutil.FromContext(ctx)
	if err := cfg.Init(h.kubernetes, applicableNamespace, storageDriver, func(format string, v ...any) {
		if logger.V(5).Enabled() {
			logger.V(5).Info(fmt.Sprintf(format, v...))
		}
	}); err != nil {
		return nil, err
	}
	// Init only scopes the release storage to the namespace. The kube client
	// still resolves the namespace of chart resources from the RESTClientGetter
	// (the kubeconfig context, "default" in-cluster), so without this the
	// resources land in a different namespace than the release.
	if kc, ok := cfg.KubeClient.(*kube.Client); ok && applicableNamespace != "" {
		kc.Namespace = applicableNamespace
	}
	return cfg, nil
}

// validateChartReference blocks chart references using dangerous URL schemes.
// Only oci:// and https:// URLs are allowed. Non-URL references (e.g. "stable/grafana")
// are permitted as they resolve through Helm's local repo configuration.
// When a Config with AllowedRegistries is provided, URL-based chart references
// must prefix-match an entry in the allowlist, and non-URL references are rejected.
func validateChartReference(chart string, cfg *Config) error {
	u, err := url.Parse(chart)
	if err != nil || u.Scheme == "" || len(u.Scheme) == 1 {
		// Non-URL references (e.g. "stable/grafana", local paths, Windows drive letters like D:\...)
		if cfg != nil && len(cfg.AllowedRegistries) > 0 {
			return fmt.Errorf("chart reference %q is not allowed: only registry URLs from the allowed list are permitted when allowed_registries is configured", chart)
		}
		return nil
	}
	switch strings.ToLower(u.Scheme) {
	case "oci", "https":
		if cfg != nil && len(cfg.AllowedRegistries) > 0 {
			cleaned := path.Clean(u.Path)
			if cleaned == "." {
				cleaned = ""
			}
			normalized := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + cleaned
			for _, allowed := range cfg.AllowedRegistries {
				if normalized == allowed || strings.HasPrefix(normalized, allowed+"/") {
					return nil
				}
			}
			return fmt.Errorf("chart reference %q is not allowed: does not match any entry in allowed_registries", chart)
		}
		return nil
	case "http":
		return fmt.Errorf("chart reference %q is not allowed: http:// scheme is blocked, use https:// or oci://", chart)
	case "file":
		return fmt.Errorf("chart reference %q is not allowed: file:// scheme is blocked", chart)
	default:
		return fmt.Errorf("chart reference %q is not allowed: only oci:// and https:// schemes are permitted", chart)
	}
}

func simplify(release ...*release.Release) []map[string]interface{} {
	ret := make([]map[string]interface{}, len(release))
	for i, r := range release {
		ret[i] = map[string]interface{}{
			"name":      r.Name,
			"namespace": r.Namespace,
			"revision":  r.Version,
		}
		if r.Chart != nil {
			ret[i]["chart"] = r.Chart.Metadata.Name
			ret[i]["chartVersion"] = r.Chart.Metadata.Version
			ret[i]["appVersion"] = r.Chart.Metadata.AppVersion
		}
		if r.Info != nil {
			ret[i]["status"] = r.Info.Status.String()
			if !r.Info.LastDeployed.IsZero() {
				ret[i]["lastDeployed"] = r.Info.LastDeployed.Format(time.RFC1123Z)
			}
		}
	}
	return ret
}

// simplifyHistory is simplify plus the description Helm records per revision
// ("Upgrade complete", "Rollback to 3", ...), which is what tells revisions apart.
func simplifyHistory(releases ...*release.Release) []map[string]interface{} {
	ret := simplify(releases...)
	for i, r := range releases {
		if r.Info != nil && r.Info.Description != "" {
			ret[i]["description"] = r.Info.Description
		}
	}
	return ret
}
