package unifiedresources

import (
	"slices"
	"sort"
	"strconv"
	"strings"
)

// ResourceSensitivity classifies how carefully Pulse should handle resource data.
type ResourceSensitivity string

const (
	ResourceSensitivityPublic     ResourceSensitivity = "public"
	ResourceSensitivityInternal   ResourceSensitivity = "internal"
	ResourceSensitivitySensitive  ResourceSensitivity = "sensitive"
	ResourceSensitivityRestricted ResourceSensitivity = "restricted"
)

// ResourceRoutingScope expresses the default local-vs-cloud decision for a resource.
type ResourceRoutingScope string

const (
	ResourceRoutingScopeCloudSummary ResourceRoutingScope = "cloud-summary"
	ResourceRoutingScopeLocalFirst   ResourceRoutingScope = "local-first"
	ResourceRoutingScopeLocalOnly    ResourceRoutingScope = "local-only"
)

// ResourceRedactionHint describes identifiers that should be removed before cloud use.
type ResourceRedactionHint string

const (
	ResourceRedactionHostname   ResourceRedactionHint = "hostname"
	ResourceRedactionIPAddress  ResourceRedactionHint = "ip-address"
	ResourceRedactionPlatformID ResourceRedactionHint = "platform-id"
	ResourceRedactionAlias      ResourceRedactionHint = "alias"
	ResourceRedactionPath       ResourceRedactionHint = "path"
)

// ResourcePolicy captures the canonical policy posture for a resource.
type ResourcePolicy struct {
	Sensitivity ResourceSensitivity   `json:"sensitivity"`
	Routing     ResourceRoutingPolicy `json:"routing"`
}

// ResourceRoutingPolicy captures the current routing posture for AI-safe handling.
type ResourceRoutingPolicy struct {
	Scope  ResourceRoutingScope    `json:"scope"`
	Redact []ResourceRedactionHint `json:"redact,omitempty"`
}

// CloneResourcePolicy returns a deep copy of the canonical resource policy.
func CloneResourcePolicy(policy *ResourcePolicy) *ResourcePolicy {
	if policy == nil {
		return nil
	}
	copyPolicy := *policy
	copyPolicy.Routing.Redact = append([]ResourceRedactionHint(nil), policy.Routing.Redact...)
	return &copyPolicy
}

// CanonicalGovernanceMetadata returns cloned policy metadata and AI-safe
// summary for a resolved resource, tolerating callers that only have routing
// location data when a full Resource record is not available.
func CanonicalGovernanceMetadata(resource *Resource) (*ResourcePolicy, string) {
	if resource == nil {
		return nil, ""
	}

	resourceCopy := *resource
	RefreshPolicyMetadata(&resourceCopy)
	return CloneResourcePolicy(resourceCopy.Policy), strings.TrimSpace(resourceCopy.AISafeSummary)
}

// RefreshPolicyMetadata derives canonical sensitivity, routing, and AI-safe summary data.
func RefreshPolicyMetadata(resource *Resource) {
	refreshPolicyMetadataWithIntern(resource, nil)
}

func refreshPolicyMetadataWithIntern(resource *Resource, summaryIntern map[string]string) {
	if resource == nil {
		return
	}

	sensitivity := classifyResourceSensitivity(resource)
	var redactBuf [5]ResourceRedactionHint
	scope, redactN := computeResourceRoutingPolicy(resource, sensitivity, &redactBuf)
	if resource.Policy == nil ||
		resource.Policy.Sensitivity != sensitivity ||
		resource.Policy.Routing.Scope != scope ||
		!slices.Equal(resource.Policy.Routing.Redact, redactBuf[:redactN]) {
		var redact []ResourceRedactionHint
		if redactN > 0 {
			redact = make([]ResourceRedactionHint, redactN)
			copy(redact, redactBuf[:redactN])
		}
		resource.Policy = &ResourcePolicy{
			Sensitivity: sensitivity,
			Routing: ResourceRoutingPolicy{
				Scope:  scope,
				Redact: redact,
			},
		}
	}

	var stack [256]byte
	buf := appendAISafeSummaryPtr(stack[:0], resource, sensitivity)
	if resource.AISafeSummary != string(buf) {
		if summaryIntern != nil {
			if cached, ok := summaryIntern[string(buf)]; ok {
				resource.AISafeSummary = cached
			} else {
				s := string(buf)
				summaryIntern[s] = s
				resource.AISafeSummary = s
			}
		} else {
			resource.AISafeSummary = string(buf)
		}
	}
}

// RefreshCanonicalMetadata derives the canonical identity and policy metadata
// for a resource in one pass.
func RefreshCanonicalMetadata(resource *Resource) {
	if resource == nil {
		return
	}

	RefreshCanonicalIdentity(resource)
	RefreshPlatformScopes(resource)
	RefreshPolicyMetadata(resource)
}

// RefreshCanonicalMetadataSlice returns a cloned slice with canonical identity
// and policy metadata refreshed for each resource.
func RefreshCanonicalMetadataSlice(resources []Resource) []Resource {
	if len(resources) == 0 {
		return resources
	}

	out := make([]Resource, len(resources))
	copy(out, resources)
	RefreshCanonicalMetadataInPlace(out)
	return out
}

// RefreshCanonicalMetadataInPlace refreshes canonical identity and policy
// metadata directly on a caller-owned slice without allocating a copy.
func RefreshCanonicalMetadataInPlace(resources []Resource) {
	for i := range resources {
		RefreshCanonicalMetadata(&resources[i])
	}
}

// Borrow the detached resource for this read-only scan. A full value copy on
// every registry read is unnecessary, including when tag precedence returns
// before any of the resource's other fields are read.
func classifyResourceSensitivity(resource *Resource) ResourceSensitivity {
	// Clones classify every registry read. Scan once without building a tag
	// map, preserving public > restricted > sensitive precedence independently
	// of tag order, and normalising each tag only once.
	tagSensitivity := ResourceSensitivityInternal
	for _, tag := range resource.Tags {
		switch strings.ToLower(strings.TrimSpace(tag)) {
		case "public":
			return ResourceSensitivityPublic
		case "restricted", "customer-data", "customer_data", "pii", "phi", "pci", "regulated", "secret", "secrets":
			tagSensitivity = ResourceSensitivityRestricted
		case "sensitive", "backup", "mail", "storage", "database", "dataset":
			if tagSensitivity != ResourceSensitivityRestricted {
				tagSensitivity = ResourceSensitivitySensitive
			}
		}
	}
	if tagSensitivity != ResourceSensitivityInternal {
		return tagSensitivity
	}

	if resource.PMG != nil {
		return ResourceSensitivityRestricted
	}
	if CanonicalResourceType(resource.Type) == ResourceTypeK8sSecret ||
		CanonicalResourceType(resource.Type) == ResourceTypeDockerSecret {
		return ResourceSensitivityRestricted
	}

	// Sensitivity is calibrated for Pulse's audience (homelab / SMB). Ordinary
	// compute workloads — VMs, containers, pods, k8s deployments/services, docker
	// services — are NOT sensitive by default: a workload's name and private LAN
	// IP are not secrets, and redacting them on cloud models cripples the
	// Assistant ("redacted by policy" everywhere). They classify as Internal
	// (cloud-summary, no redaction) and only escalate via the tag checks above
	// (database, backup, customer-data, secret, ...) or the explicit
	// secret/PMG/RBAC types below. Data-at-rest, configuration, RBAC, and storage
	// resources stay Sensitive because they can carry secret material or expose
	// the contents/locations of protected data.
	switch CanonicalResourceType(resource.Type) {
	case ResourceTypeK8sPV,
		ResourceTypeK8sPVC,
		ResourceTypeK8sStorageClass,
		ResourceTypeK8sConfigMap,
		ResourceTypeK8sServiceAccount,
		ResourceTypeK8sRole,
		ResourceTypeK8sClusterRole,
		ResourceTypeK8sRoleBinding,
		ResourceTypeK8sClusterRoleBinding,
		ResourceTypeDockerConfig,
		ResourceTypeStorage,
		ResourceTypeNetwork,
		ResourceTypePBS,
		ResourceTypePhysicalDisk,
		ResourceTypeCeph,
		ResourceTypeNetworkShare:
		return ResourceSensitivitySensitive
	}

	if resource.TrueNAS != nil {
		return ResourceSensitivitySensitive
	}
	if resource.Agent != nil && (resource.Agent.Unraid != nil || resource.Agent.StorageRisk != nil) {
		return ResourceSensitivitySensitive
	}

	return ResourceSensitivityInternal
}

func buildResourceRoutingPolicy(resource Resource, sensitivity ResourceSensitivity) ResourceRoutingPolicy {
	return buildResourceRoutingPolicyPtr(&resource, sensitivity)
}

func buildResourceRoutingPolicyPtr(resource *Resource, sensitivity ResourceSensitivity) ResourceRoutingPolicy {
	var buf [5]ResourceRedactionHint
	scope, n := computeResourceRoutingPolicy(resource, sensitivity, &buf)
	policy := ResourceRoutingPolicy{Scope: scope}
	if n > 0 {
		out := make([]ResourceRedactionHint, n)
		copy(out, buf[:n])
		policy.Redact = out
	}
	return policy
}

func computeResourceRoutingPolicy(resource *Resource, sensitivity ResourceSensitivity, buf *[5]ResourceRedactionHint) (ResourceRoutingScope, int) {
	var scope ResourceRoutingScope
	switch sensitivity {
	case ResourceSensitivityPublic, ResourceSensitivityInternal:
		scope = ResourceRoutingScopeCloudSummary
	case ResourceSensitivitySensitive:
		scope = ResourceRoutingScopeLocalFirst
	case ResourceSensitivityRestricted:
		scope = ResourceRoutingScopeLocalOnly
	default:
		scope = ResourceRoutingScopeLocalFirst
	}

	// All possible hints are distinct in this fixed order (at most 5),
	// matching uniqueRedactionHints without allocating a map.
	n := 0
	if sensitivity == ResourceSensitivitySensitive || sensitivity == ResourceSensitivityRestricted {
		if resourceHasHostnamePtr(resource) {
			buf[n] = ResourceRedactionHostname
			n++
		}
		if len(resource.Identity.IPAddresses) > 0 {
			buf[n] = ResourceRedactionIPAddress
			n++
		}
		if resourceHasPlatformIdentityPtr(resource) {
			buf[n] = ResourceRedactionPlatformID
			n++
			buf[n] = ResourceRedactionAlias
			n++
		}
	}
	if resourceHasFilesystemPathPtr(resource) {
		buf[n] = ResourceRedactionPath
		n++
	}
	return scope, n
}

func buildAISafeSummary(resource Resource, sensitivity ResourceSensitivity) string {
	var stack [256]byte
	return string(appendAISafeSummaryPtr(stack[:0], &resource, sensitivity))
}

func appendAISafeSummaryPtr(buf []byte, resource *Resource, sensitivity ResourceSensitivity) []byte {
	buf = append(buf, resourceSummaryTypeForType(resource.Type)...)
	buf = append(buf, " resource"...)

	if status := strings.TrimSpace(string(resource.Status)); status != "" {
		buf = append(buf, "; status "...)
		buf = append(buf, status...)
	}

	if len(resource.Sources) > 0 {
		buf = appendAISafeSummarySources(buf, resource.Sources)
	}

	if resource.ParentID != nil && strings.TrimSpace(*resource.ParentID) != "" {
		buf = append(buf, "; linked to parent resource"...)
	}
	if resource.ChildCount > 0 {
		buf = append(buf, "; "...)
		buf = strconv.AppendInt(buf, int64(resource.ChildCount), 10)
		buf = append(buf, " child resources"...)
	}
	if resource.IncidentCount > 0 {
		buf = append(buf, "; "...)
		buf = strconv.AppendInt(buf, int64(resource.IncidentCount), 10)
		buf = append(buf, " incident"...)
		if resource.IncidentCount != 1 {
			buf = append(buf, 's')
		}
		if severity := strings.TrimSpace(string(resource.IncidentSeverity)); severity != "" {
			buf = append(buf, ", "...)
			buf = append(buf, severity...)
			buf = append(buf, " severity"...)
		}
	}

	switch sensitivity {
	case ResourceSensitivitySensitive, ResourceSensitivityRestricted:
		buf = append(buf, "; "...)
		buf = append(buf, resourceAISafeSummaryPolicySuffix(sensitivity)...)
	}

	return buf
}

func appendAISafeSummarySources(buf []byte, raw []DataSource) []byte {
	if len(raw) == 1 {
		if trimmed := strings.TrimSpace(string(raw[0])); trimmed != "" {
			buf = append(buf, "; sources "...)
			buf = append(buf, trimmed...)
		}
		return buf
	}

	if len(raw) <= 12 {
		var small [12]string
		n := 0
		ascii := true
		for _, source := range raw {
			trimmed := strings.TrimSpace(string(source))
			if trimmed == "" {
				continue
			}
			for i := 0; i < len(trimmed); i++ {
				if trimmed[i] >= 0x80 {
					ascii = false
					break
				}
			}
			small[n] = trimmed
			n++
		}
		if n == 0 {
			return buf
		}
		if ascii {
			for i := 1; i < n; i++ {
				cur := small[i]
				j := i - 1
				for j >= 0 && small[j] > cur {
					small[j+1] = small[j]
					j--
				}
				small[j+1] = cur
			}
			buf = append(buf, "; sources "...)
			first := true
			for i := 0; i < n; i++ {
				dup := false
				for j := 0; j < i; j++ {
					if strings.EqualFold(small[j], small[i]) {
						dup = true
						break
					}
				}
				if dup {
					continue
				}
				if !first {
					buf = append(buf, '+')
				}
				buf = append(buf, small[i]...)
				first = false
			}
			return buf
		}
	}

	sources := make([]string, 0, len(raw))
	for _, source := range raw {
		if trimmed := strings.TrimSpace(string(source)); trimmed != "" {
			sources = append(sources, trimmed)
		}
	}
	if len(sources) == 0 {
		return buf
	}
	sort.Strings(sources)
	sources = uniqueTrimmed(sources...)
	if len(sources) == 0 {
		return buf
	}
	buf = append(buf, "; sources "...)
	for i, src := range sources {
		if i > 0 {
			buf = append(buf, '+')
		}
		buf = append(buf, src...)
	}
	return buf
}

func resourceAISafeSummaryPolicySuffix(sensitivity ResourceSensitivity) string {
	switch sensitivity {
	case ResourceSensitivitySensitive:
		return "redacted for cloud summary"
	case ResourceSensitivityRestricted:
		return "local-only context"
	default:
		return ""
	}
}

func resourceSummaryType(resource Resource) string {
	return resourceSummaryTypeForType(resource.Type)
}

func resourceSummaryTypeForType(resourceType ResourceType) string {
	switch CanonicalResourceType(resourceType) {
	case ResourceTypeAgent:
		return "agent"
	case ResourceTypeVM:
		return "virtual machine"
	case ResourceTypeSystemContainer:
		return "system container"
	case ResourceTypeAppContainer:
		return "application container"
	case ResourceTypeDockerService:
		return "docker service"
	case ResourceTypeDockerSwarmNode:
		return "docker swarm node"
	case ResourceTypeDockerSecret:
		return "docker swarm secret"
	case ResourceTypeDockerConfig:
		return "docker swarm config"
	case ResourceTypeK8sCluster:
		return "kubernetes cluster"
	case ResourceTypeK8sNode:
		return "kubernetes node"
	case ResourceTypePod:
		return "kubernetes pod"
	case ResourceTypeK8sDeployment:
		return "kubernetes deployment"
	case ResourceTypeK8sReplicaSet:
		return "kubernetes replicaset"
	case ResourceTypeK8sNamespace:
		return "kubernetes namespace"
	case ResourceTypeK8sService:
		return "kubernetes service"
	case ResourceTypeK8sStatefulSet:
		return "kubernetes statefulset"
	case ResourceTypeK8sDaemonSet:
		return "kubernetes daemonset"
	case ResourceTypeK8sJob:
		return "kubernetes job"
	case ResourceTypeK8sCronJob:
		return "kubernetes cronjob"
	case ResourceTypeK8sIngress:
		return "kubernetes ingress"
	case ResourceTypeK8sEndpointSlice:
		return "kubernetes endpointslice"
	case ResourceTypeK8sNetworkPolicy:
		return "kubernetes network policy"
	case ResourceTypeK8sPV:
		return "kubernetes persistent volume"
	case ResourceTypeK8sPVC:
		return "kubernetes persistent volume claim"
	case ResourceTypeK8sStorageClass:
		return "kubernetes storage class"
	case ResourceTypeK8sConfigMap:
		return "kubernetes configmap"
	case ResourceTypeK8sSecret:
		return "kubernetes secret"
	case ResourceTypeK8sServiceAccount:
		return "kubernetes serviceaccount"
	case ResourceTypeK8sRole:
		return "kubernetes role"
	case ResourceTypeK8sClusterRole:
		return "kubernetes clusterrole"
	case ResourceTypeK8sRoleBinding:
		return "kubernetes rolebinding"
	case ResourceTypeK8sClusterRoleBinding:
		return "kubernetes clusterrolebinding"
	case ResourceTypeK8sResourceQuota:
		return "kubernetes resource quota"
	case ResourceTypeK8sLimitRange:
		return "kubernetes limit range"
	case ResourceTypeK8sPDB:
		return "kubernetes pod disruption budget"
	case ResourceTypeK8sHPA:
		return "kubernetes horizontal pod autoscaler"
	case ResourceTypeK8sEvent:
		return "kubernetes event"
	case ResourceTypeStorage:
		return "storage"
	case ResourceTypeNetwork:
		return "network"
	case ResourceTypePBS:
		return "backup server"
	case ResourceTypePMG:
		return "mail gateway"
	case ResourceTypeCeph:
		return "ceph cluster"
	case ResourceTypePhysicalDisk:
		return "physical disk"
	case ResourceTypeNetworkShare:
		return "network share"
	default:
		if trimmed := strings.TrimSpace(string(CanonicalResourceType(resourceType))); trimmed != "" {
			return trimmed
		}
		return "resource"
	}
}

func resourceHasHostnamePtr(resource *Resource) bool {
	if canonicalHostname(resource) != "" {
		return true
	}
	return strings.TrimSpace(resource.Name) != ""
}

func resourceHasPlatformIdentityPtr(resource *Resource) bool {
	if resource.Canonical == nil {
		return false
	}
	if strings.TrimSpace(resource.Canonical.PlatformID) != "" || strings.TrimSpace(resource.Canonical.PrimaryID) != "" {
		return true
	}
	return len(resource.Canonical.Aliases) > 0
}

func resourceHasFilesystemPathPtr(resource *Resource) bool {
	if resource.Storage != nil && strings.TrimSpace(resource.Storage.Path) != "" {
		return true
	}
	if resource.TrueNAS != nil && resource.TrueNAS.Share != nil && strings.TrimSpace(resource.TrueNAS.Share.Path) != "" {
		return true
	}
	return false
}
