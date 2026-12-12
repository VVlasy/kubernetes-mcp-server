package helm

import (
	"fmt"
	"math"

	"github.com/containers/kubernetes-mcp-server/pkg/helm"
	"github.com/containers/kubernetes-mcp-server/pkg/kubernetes"
	"github.com/google/jsonschema-go/jsonschema"
	"k8s.io/utils/ptr"

	"github.com/containers/kubernetes-mcp-server/pkg/api"
)

func initHelm() []api.ServerTool {
	return []api.ServerTool{
		{Tool: api.Tool{
			Name:        "helm_install",
			Description: "Install (deploy) a Helm chart to create a release in the current or provided namespace",
			InputSchema: &jsonschema.Schema{
				Type: "object",
				Properties: map[string]*jsonschema.Schema{
					"chart": {
						Type:        "string",
						Description: "Chart reference to install (for example: stable/grafana, oci://ghcr.io/nginxinc/charts/nginx-ingress)",
					},
					"values": {
						Type:        "object",
						Description: "Values to pass to the Helm chart (Optional)",
						Properties:  make(map[string]*jsonschema.Schema),
					},
					"name": {
						Type:        "string",
						Description: "Name of the Helm release (Optional, random name if not provided)",
					},
					"namespace": {
						Type:        "string",
						Description: "Namespace to install the Helm chart in (Optional, current namespace if not provided)",
					},
				},
				Required: []string{"chart"},
			},
			Annotations: api.ToolAnnotations{
				Title:           "Helm: Install",
				DestructiveHint: ptr.To(false),
				IdempotentHint:  nil, // TODO: consider replacing implementation with equivalent to: helm upgrade --install
				OpenWorldHint:   ptr.To(true),
			},
		}, RBAC: api.RBACUnbounded("Permissions depend on resources contained in the referenced Helm chart"), Handler: helmInstall},
		{Tool: api.Tool{
			Name:        "helm_list",
			Description: "List all the Helm releases in the current or provided namespace (or in all namespaces if specified). Use limit and offset to page the releases returned to you. Helm loads release secrets before applying that page, so a secret list that exceeds max_backend_response_bytes can still fail.",
			InputSchema: &jsonschema.Schema{
				Type: "object",
				Properties: map[string]*jsonschema.Schema{
					"namespace": {
						Type:        "string",
						Description: "Namespace to list Helm releases from (Optional, current namespace if not provided)",
					},
					"all_namespaces": {
						Type:        "boolean",
						Description: "If true, lists all Helm releases in all namespaces ignoring the namespace argument (Optional)",
					},
					"limit": {
						Type:        "integer",
						Description: "Maximum number of releases to return. Omit or set to 0 to return every release Helm loaded. A full page tells you the next offset.",
						Minimum:     ptr.To(float64(0)),
					},
					"offset": {
						Type:        "integer",
						Description: "Number of releases to skip. Send the next offset from a full page, with the same limit.",
						Minimum:     ptr.To(float64(0)),
					},
				},
			},
			Annotations: api.ToolAnnotations{
				Title:           "Helm: List",
				ReadOnlyHint:    ptr.To(true),
				DestructiveHint: ptr.To(false),
				OpenWorldHint:   ptr.To(true),
			},
		}, RBAC: api.RBACBounded(
			api.RBACRequirement{
				Verbs:     []string{"list"},
				Target:    api.RBACTarget{Resource: &api.RBACResourceTarget{Resource: "secrets"}},
				Namespace: &api.RBACNamespace{AllNamespaces: true},
			},
			api.RBACRequirement{
				Verbs:     []string{"list"},
				Target:    api.RBACTarget{Resource: &api.RBACResourceTarget{Resource: "configmaps"}},
				Namespace: &api.RBACNamespace{AllNamespaces: true},
			},
		), Handler: helmList},
		{Tool: api.Tool{
			Name:        "helm_uninstall",
			Description: "Uninstall a Helm release in the current or provided namespace",
			InputSchema: &jsonschema.Schema{
				Type: "object",
				Properties: map[string]*jsonschema.Schema{
					"name": {
						Type:        "string",
						Description: "Name of the Helm release to uninstall",
					},
					"namespace": {
						Type:        "string",
						Description: "Namespace to uninstall the Helm release from (Optional, current namespace if not provided)",
					},
				},
				Required: []string{"name"},
			},
			Annotations: api.ToolAnnotations{
				Title:           "Helm: Uninstall",
				DestructiveHint: ptr.To(true),
				IdempotentHint:  ptr.To(true),
				OpenWorldHint:   ptr.To(true),
			},
		}, RBAC: api.RBACUnbounded("Permissions depend on resources contained in the installed Helm release"), Handler: helmUninstall},
		{Tool: api.Tool{
			Name: "helm_upgrade",
			Description: "Upgrade an existing Helm release to a chart version and/or new values in the current or provided namespace. " +
				"By default the values the release was given before are kept and the provided values are merged over them, on top of the new chart's defaults (like helm upgrade --reset-then-reuse-values)",
			InputSchema: &jsonschema.Schema{
				Type: "object",
				Properties: map[string]*jsonschema.Schema{
					"name": {
						Type:        "string",
						Description: "Name of the Helm release to upgrade",
					},
					"chart": {
						Type:        "string",
						Description: "Chart reference to upgrade to (for example: stable/grafana, oci://ghcr.io/nginxinc/charts/nginx-ingress, https://example.com/charts/app-1.2.3.tgz)",
					},
					"version": {
						Type:        "string",
						Description: "Chart version to upgrade to, for repository and OCI references (Optional, latest if not provided)",
					},
					"values": {
						Type:        "object",
						Description: "Values to set on the release (Optional). Merged over the current values unless reuse_values is false",
						Properties:  make(map[string]*jsonschema.Schema),
					},
					"reuse_values": {
						Type:        "boolean",
						Description: "Keep the values the release was given before and merge the provided values over them, on top of the new chart's defaults like helm upgrade --reset-then-reuse-values (Optional, default true). If false, only the chart defaults plus the provided values are used",
					},
					"namespace": {
						Type:        "string",
						Description: "Namespace of the Helm release (Optional, current namespace if not provided)",
					},
				},
				Required: []string{"name", "chart"},
			},
			Annotations: api.ToolAnnotations{
				Title:           "Helm: Upgrade",
				DestructiveHint: ptr.To(true),
				IdempotentHint:  ptr.To(false),
				OpenWorldHint:   ptr.To(true),
			},
		}, RBAC: api.RBACUnbounded("Permissions depend on resources contained in the referenced Helm chart"), Handler: helmUpgrade},
		{Tool: api.Tool{
			Name:        "helm_rollback",
			Description: "Roll back a Helm release to a previous revision in the current or provided namespace",
			InputSchema: &jsonschema.Schema{
				Type: "object",
				Properties: map[string]*jsonschema.Schema{
					"name": {
						Type:        "string",
						Description: "Name of the Helm release to roll back",
					},
					"revision": {
						Type:        "integer",
						Description: "Revision to roll back to (Optional, the previous revision if not provided). See helm_history",
					},
					"namespace": {
						Type:        "string",
						Description: "Namespace of the Helm release (Optional, current namespace if not provided)",
					},
				},
				Required: []string{"name"},
			},
			Annotations: api.ToolAnnotations{
				Title:           "Helm: Rollback",
				DestructiveHint: ptr.To(true),
				IdempotentHint:  ptr.To(false),
				OpenWorldHint:   ptr.To(true),
			},
		}, RBAC: api.RBACUnbounded("Permissions depend on resources contained in the Helm release"), Handler: helmRollback},
		{Tool: api.Tool{
			Name:        "helm_history",
			Description: "List the revisions of a Helm release (chart version, status and description of each) in the current or provided namespace",
			InputSchema: &jsonschema.Schema{
				Type: "object",
				Properties: map[string]*jsonschema.Schema{
					"name": {
						Type:        "string",
						Description: "Name of the Helm release",
					},
					"max": {
						Type:        "integer",
						Description: "Maximum number of most recent revisions to return (Optional, all if not provided)",
					},
					"namespace": {
						Type:        "string",
						Description: "Namespace of the Helm release (Optional, current namespace if not provided)",
					},
				},
				Required: []string{"name"},
			},
			Annotations: api.ToolAnnotations{
				Title:           "Helm: History",
				ReadOnlyHint:    ptr.To(true),
				DestructiveHint: ptr.To(false),
				OpenWorldHint:   ptr.To(true),
			},
		}, RBAC: api.RBACBounded(
			api.RBACRequirement{
				Verbs:  []string{"list"},
				Target: api.RBACTarget{Resource: &api.RBACResourceTarget{Resource: "secrets"}},
			},
		), Handler: helmHistory},
	}
}

func helmPage(p *api.Params) (int, int, error) {
	limit := p.OptionalInt64("limit", 0)
	offset := p.OptionalInt64("offset", 0)
	if err := p.Err(); err != nil {
		return 0, 0, err
	}
	if limit < 0 {
		return 0, 0, fmt.Errorf("limit must be greater than or equal to 0")
	}
	if offset < 0 {
		return 0, 0, fmt.Errorf("offset must be greater than or equal to 0")
	}
	if limit > int64(math.MaxInt) || offset > int64(math.MaxInt) {
		return 0, 0, fmt.Errorf("limit and offset must fit in an integer")
	}
	return int(limit), int(offset), nil
}

func newHelmClient(params api.ToolHandlerParams) (*helm.Helm, error) {
	if params.Config == nil {
		return nil, fmt.Errorf("config is required")
	}
	var cfg *helm.Config
	if c, ok := params.Config.GetToolsetConfig("helm"); ok {
		if hc, ok := c.(*helm.Config); ok {
			cfg = hc
		}
	}
	return helm.NewHelm(params, cfg), nil
}

func helmInstall(params api.ToolHandlerParams) (*api.ToolCallResult, error) {
	var chart string
	ok := false
	if chart, ok = params.GetArguments()["chart"].(string); !ok {
		return api.NewToolCallResult("", fmt.Errorf("failed to install helm chart, missing argument chart")), nil
	}
	values := map[string]interface{}{}
	if v, ok := params.GetArguments()["values"].(map[string]interface{}); ok {
		values = v
	}
	name := ""
	if v, ok := params.GetArguments()["name"].(string); ok {
		name = v
	}
	namespace := ""
	if v, ok := params.GetArguments()["namespace"].(string); ok {
		namespace = v
	}
	client, err := newHelmClient(params)
	if err != nil {
		return api.NewToolCallResult("", err), nil
	}
	ret, err := client.Install(params, chart, values, name, namespace)
	if err != nil {
		return api.NewToolCallResult("", fmt.Errorf("failed to install helm chart '%s': %w", chart, err)), nil
	}
	return api.NewToolCallResult(ret, err), nil
}

func helmList(params api.ToolHandlerParams) (*api.ToolCallResult, error) {
	p := api.WrapParams(params)
	allNamespaces := p.OptionalBool("all_namespaces", false)
	namespace := p.OptionalString("namespace", "")
	limit, offset, pageErr := helmPage(p)
	if pageErr != nil {
		return api.NewToolCallResult("", fmt.Errorf("failed to list helm releases: %w", pageErr)), nil
	}
	client, err := newHelmClient(params)
	if err != nil {
		return api.NewToolCallResult("", err), nil
	}
	ret, err := client.List(params.Context, namespace, allNamespaces, limit, offset)
	if err != nil {
		if kubernetes.IsResponseTooLarge(err) {
			err = fmt.Errorf("%w; retry with a smaller limit", err)
		}
		return api.NewToolCallResult("", fmt.Errorf("failed to list helm releases in namespace '%s': %w", namespace, err)), nil
	}
	return api.NewToolCallResult(ret, err), nil
}

func helmUninstall(params api.ToolHandlerParams) (*api.ToolCallResult, error) {
	var name string
	ok := false
	if name, ok = params.GetArguments()["name"].(string); !ok {
		return api.NewToolCallResult("", fmt.Errorf("failed to uninstall helm chart, missing argument name")), nil
	}
	namespace := ""
	if v, ok := params.GetArguments()["namespace"].(string); ok {
		namespace = v
	}
	client, err := newHelmClient(params)
	if err != nil {
		return api.NewToolCallResult("", err), nil
	}
	ret, err := client.Uninstall(params.Context, name, namespace)
	if err != nil {
		return api.NewToolCallResult("", fmt.Errorf("failed to uninstall helm chart '%s': %w", name, err)), nil
	}
	return api.NewToolCallResult(ret, err), nil
}

func helmUpgrade(params api.ToolHandlerParams) (*api.ToolCallResult, error) {
	p := api.WrapParams(params)
	name := p.RequiredString("name")
	chart := p.RequiredString("chart")
	version := p.OptionalString("version", "")
	reuseValues := p.OptionalBool("reuse_values", true)
	namespace := p.OptionalString("namespace", "")
	if err := p.Err(); err != nil {
		return api.NewToolCallResult("", fmt.Errorf("failed to upgrade helm release: %w", err)), nil
	}
	values := map[string]interface{}{}
	if v, ok := params.GetArguments()["values"].(map[string]interface{}); ok {
		values = v
	}
	client, err := newHelmClient(params)
	if err != nil {
		return api.NewToolCallResult("", err), nil
	}
	ret, err := client.Upgrade(params, name, chart, version, values, namespace, reuseValues)
	if err != nil {
		return api.NewToolCallResult("", fmt.Errorf("failed to upgrade helm release '%s': %w", name, err)), nil
	}
	return api.NewToolCallResult(ret, nil), nil
}

func helmRollback(params api.ToolHandlerParams) (*api.ToolCallResult, error) {
	p := api.WrapParams(params)
	name := p.RequiredString("name")
	revision := p.OptionalInt64("revision", 0)
	namespace := p.OptionalString("namespace", "")
	if err := p.Err(); err != nil {
		return api.NewToolCallResult("", fmt.Errorf("failed to roll back helm release: %w", err)), nil
	}
	if revision < 0 {
		return api.NewToolCallResult("", fmt.Errorf("failed to roll back helm release: revision must not be negative")), nil
	}
	client, err := newHelmClient(params)
	if err != nil {
		return api.NewToolCallResult("", err), nil
	}
	ret, err := client.Rollback(params.Context, name, int(revision), namespace)
	if err != nil {
		return api.NewToolCallResult("", fmt.Errorf("failed to roll back helm release '%s': %w", name, err)), nil
	}
	return api.NewToolCallResult(ret, nil), nil
}

func helmHistory(params api.ToolHandlerParams) (*api.ToolCallResult, error) {
	p := api.WrapParams(params)
	name := p.RequiredString("name")
	max := p.OptionalInt64("max", 0)
	namespace := p.OptionalString("namespace", "")
	if err := p.Err(); err != nil {
		return api.NewToolCallResult("", fmt.Errorf("failed to get helm release history: %w", err)), nil
	}
	client, err := newHelmClient(params)
	if err != nil {
		return api.NewToolCallResult("", err), nil
	}
	ret, err := client.History(params.Context, name, namespace, int(max))
	if err != nil {
		return api.NewToolCallResult("", fmt.Errorf("failed to get helm release history '%s': %w", name, err)), nil
	}
	return api.NewToolCallResult(ret, nil), nil
}
