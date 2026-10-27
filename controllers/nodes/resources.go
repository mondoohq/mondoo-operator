// Copyright Mondoo, Inc. 2026
// SPDX-License-Identifier: BUSL-1.1

package nodes

import (
	"crypto/sha256"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/yaml"

	// That's the mod k8s relies on https://github.com/kubernetes/kubernetes/blob/master/go.mod#L63

	"go.mondoo.com/mondoo-operator/api/v1alpha2"
	"go.mondoo.com/mondoo-operator/pkg/constants"
	"go.mondoo.com/mondoo-operator/pkg/utils/gomemlimit"
	"go.mondoo.com/mondoo-operator/pkg/utils/k8s"
	mondoo "go.mondoo.com/mondoo-operator/pkg/utils/mondoo"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
)

const (
	CronJobNameBase                = "-node-"
	DeploymentNameBase             = "-node-"
	DaemonSetNameBase              = "-node"
	GarbageCollectCronJobNameBase  = "-node-gc"
	InventoryConfigMapBase         = "-node-inventory"
	InventoryConfigMapWithNodeBase = "-node-inventory-"

	// minNodeHashLen is the minimum number of hash chars used to replace a node name.
	// Fewer chars make it likely that two nodes end up with the same resource name.
	minNodeHashLen = 8

	ignoreQueryAnnotationPrefix = "policies.k8s.mondoo.com/"

	ignoreAnnotationValue            = "ignore"
	nodeInventoryTemplatePath        = "/etc/opt/mondoo/inventory_template.yml"
	nodeInventoryRenderedPath        = "/tmp/mondoo-node-inventory.yml"
	nodeInventoryNodeNamePlaceholder = "__MONDOO_NODE_NAME__"

	// nodeInventoryConfigMapKey holds the inventory with the node name placeholder, which
	// the render-node-inventory init container turns into the inventory file of its node.
	nodeInventoryConfigMapKey = "inventory-file-template"
	// legacyNodeInventoryConfigMapKey holds the same inventory as a cnspec Go template.
	// Node scan Pods created by an operator release that passed --inventory-template mount
	// this key, and cnspec serve reads it again before every scan. It has to keep its
	// template form while such Pods are still running, during an operator upgrade or a
	// slow DaemonSet rollout; otherwise they report an asset named after the placeholder.
	// TODO: drop this key once releases that mounted it are out of support.
	legacyNodeInventoryConfigMapKey  = "inventory"
	renderNodeInventoryContainerName = "render-node-inventory"
)

// CronJob creates a CronJob for node scanning
func CronJob(image, renderImage string, node corev1.Node, m *v1alpha2.MondooAuditConfig, isOpenshift bool, cfg v1alpha2.MondooOperatorConfig) *batchv1.CronJob {
	ls := NodeScanningLabels(*m)
	cmd := []string{
		"cnspec", "scan", "local",
		"--config", "/etc/opt/mondoo/mondoo.yml",
		"--inventory-file", nodeInventoryRenderedPath,
		"--report-type", "none",
	}

	// Add API proxy if configured (respect SkipProxyForCnspec since node scanning uses cnspec)
	if !cfg.Spec.SkipProxyForCnspec {
		if apiProxy := k8s.APIProxyURL(cfg); apiProxy != nil {
			cmd = append(cmd, "--api-proxy", *apiProxy)
		}
	}

	var proxyEnvVars []corev1.EnvVar
	if !cfg.Spec.SkipProxyForCnspec {
		proxyEnvVars = k8s.ProxyEnvVars(cfg)
	}

	// A node scan profile gives a group of nodes its own resources and tolerations. Nodes
	// without a matching profile keep the settings of spec.nodes.
	profile := ProfileForNode(m.Spec.Nodes, node)
	containerResources := k8s.ResourcesRequirementsWithDefaults(
		ProfileResources(m.Spec.Nodes, profile), k8s.DefaultNodeScanningResources)
	gcLimit := gomemlimit.CalculateGoMemLimit(containerResources)
	gcPercent := gomemlimit.CalculateNodeScanGoGC(containerResources)
	scanCommand, scanArgs := nodeScanCommand(
		cmd,
		nodeScanStartDelay(node.Name, m.Spec.Nodes.ScheduleSpread.Duration),
	)

	cj := &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{
			Name:      CronJobName(m.Name, node.Name),
			Namespace: m.Namespace,
			Labels:    ls,
			Annotations: map[string]string{
				ignoreQueryAnnotationPrefix + "mondoo-kubernetes-security-cronjob-runasnonroot": ignoreAnnotationValue,
			},
		},
		Spec: batchv1.CronJobSpec{
			Schedule:                   m.Spec.Nodes.Schedule,
			Suspend:                    ptr.To(m.Spec.Nodes.Suspend || m.Status.ScanningPaused),
			ConcurrencyPolicy:          batchv1.ForbidConcurrent,
			SuccessfulJobsHistoryLimit: ptr.To(int32(1)),
			FailedJobsHistoryLimit:     ptr.To(int32(1)),
			JobTemplate: batchv1.JobTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: ls,
					Annotations: map[string]string{
						ignoreQueryAnnotationPrefix + "mondoo-kubernetes-security-job-runasnonroot": ignoreAnnotationValue,
					},
				},
				Spec: batchv1.JobSpec{
					// Allow one retry for node scanning (transient issues possible)
					BackoffLimit: ptr.To(int32(1)),
					Template: corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{
							Labels: ls,
							Annotations: map[string]string{
								ignoreQueryAnnotationPrefix + "mondoo-kubernetes-security-pod-runasnonroot": ignoreAnnotationValue,
							},
						},
						Spec: corev1.PodSpec{
							NodeName:          node.Name,
							PriorityClassName: m.Spec.Nodes.PriorityClassName,
							RestartPolicy:     corev1.RestartPolicyOnFailure,
							Tolerations:       ProfileTolerations(node, profile),
							// The node scanning does not use the Kubernetes API at all, therefore the service account token
							// should not be mounted at all.
							AutomountServiceAccountToken: ptr.To(false),
							InitContainers: []corev1.Container{
								renderNodeInventoryInitContainer(node.Name, renderImage),
							},
							Containers: []corev1.Container{
								{
									Image:     image,
									Name:      "cnspec",
									Command:   scanCommand,
									Args:      scanArgs,
									Resources: containerResources,
									SecurityContext: &corev1.SecurityContext{
										AllowPrivilegeEscalation: ptr.To(isOpenshift),
										ReadOnlyRootFilesystem:   ptr.To(true),
										RunAsNonRoot:             ptr.To(false),
										RunAsUser:                ptr.To(int64(0)),
										Capabilities:             nodeScanCapabilities(isOpenshift),
										// RHCOS requires fully privileged mode for node scanning.
										Privileged: ptr.To(isOpenshift),
									},
									VolumeMounts: []corev1.VolumeMount{
										{Name: "root", ReadOnly: true, MountPath: "/mnt/host/"},
										{Name: "config", ReadOnly: true, MountPath: "/etc/opt/"},
										{Name: "temp", MountPath: "/tmp"},
									},
									Env: k8s.MergeEnv(append([]corev1.EnvVar{
										{Name: "DEBUG", Value: "false"},
										{Name: "MONDOO_PROCFS", Value: "on"},
										{Name: "MONDOO_AUTO_UPDATE", Value: "false"},
										{Name: constants.MondooParallelismEnv, Value: constants.DefaultMondooParallelism},
										{Name: "NODE_NAME", Value: node.Name},
										{Name: "GOGC", Value: gcPercent},
										{Name: "GOMEMLIMIT", Value: gcLimit},
									}, proxyEnvVars...), m.Spec.Nodes.Env),
									TerminationMessagePath:   "/dev/termination-log",
									TerminationMessagePolicy: corev1.TerminationMessageReadFile,
									ImagePullPolicy:          m.Spec.Scanner.Image.PullPolicyOrDefault(),
								},
							},
							Volumes: []corev1.Volume{
								{
									Name: "root",
									VolumeSource: corev1.VolumeSource{
										HostPath: &corev1.HostPathVolumeSource{Path: "/", Type: ptr.To(corev1.HostPathUnset)},
									},
								},
								{
									Name: "config",
									VolumeSource: corev1.VolumeSource{
										Projected: &corev1.ProjectedVolumeSource{
											DefaultMode: ptr.To(corev1.ProjectedVolumeSourceDefaultMode),
											Sources: []corev1.VolumeProjection{
												{
													ConfigMap: &corev1.ConfigMapProjection{
														LocalObjectReference: corev1.LocalObjectReference{Name: ConfigMapName(m.Name)},
														Items:                []corev1.KeyToPath{{Key: nodeInventoryConfigMapKey, Path: "mondoo/inventory_template.yml"}},
													},
												},
												{
													Secret: &corev1.SecretProjection{
														LocalObjectReference: k8s.ConfigSecretRef(*m),
														Items:                []corev1.KeyToPath{{Key: "config", Path: "mondoo/mondoo.yml"}},
													},
												},
											},
										},
									},
								},
								{
									Name:         "temp",
									VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}},
								},
							},
						},
					},
				},
			},
		},
	}

	// Add imagePullSecrets from MondooOperatorConfig
	if len(cfg.Spec.ImagePullSecrets) > 0 {
		cj.Spec.JobTemplate.Spec.Template.Spec.ImagePullSecrets = append(
			cj.Spec.JobTemplate.Spec.Template.Spec.ImagePullSecrets,
			cfg.Spec.ImagePullSecrets...)
	}

	k8s.ApplyJobOverrides(cj, k8s.MergeJobOverrides(m.Spec.JobOverrides, m.Spec.Nodes.JobOverrides))

	return cj
}

// DaemonSet creates a DaemonSet for node scanning
func DaemonSet(m v1alpha2.MondooAuditConfig, isOpenshift bool, image, renderImage string, cfg v1alpha2.MondooOperatorConfig, tolerations []corev1.Toleration) *appsv1.DaemonSet {
	return daemonSet(m, isOpenshift, image, renderImage, cfg, tolerations, nil)
}

func DaemonSetForScannerSet(m v1alpha2.MondooAuditConfig, isOpenshift bool, image, renderImage string, cfg v1alpha2.MondooOperatorConfig, tolerations []corev1.Toleration, set v1alpha2.NodeScannerSet) *appsv1.DaemonSet {
	return daemonSet(m, isOpenshift, image, renderImage, cfg, tolerations, &set)
}

func daemonSet(m v1alpha2.MondooAuditConfig, isOpenshift bool, image, renderImage string, cfg v1alpha2.MondooOperatorConfig, tolerations []corev1.Toleration, set *v1alpha2.NodeScannerSet) *appsv1.DaemonSet {
	scannerSetName := scannerSetNameValue(set)
	labels := NodeScanningLabelsForScannerSet(m, scannerSetName)
	cmd := []string{
		"cnspec", "serve",
		"--config", "/etc/opt/mondoo/mondoo.yml",
		"--inventory-file", nodeInventoryRenderedPath,
		"--timer", fmt.Sprintf("%d", m.Spec.Nodes.IntervalTimer),
	}
	// Add API proxy if configured (respect SkipProxyForCnspec since node scanning uses cnspec)
	if !cfg.Spec.SkipProxyForCnspec {
		if apiProxy := k8s.APIProxyURL(cfg); apiProxy != nil {
			cmd = append(cmd, "--api-proxy", *apiProxy)
		}
	}

	var proxyEnvVars []corev1.EnvVar
	if !cfg.Spec.SkipProxyForCnspec {
		proxyEnvVars = k8s.ProxyEnvVars(cfg)
	}

	nodeSpec := nodeScannerSpecForSet(m.Spec.Nodes, set)
	containerResources := k8s.ResourcesRequirementsWithDefaults(nodeSpec.Resources, k8s.DefaultNodeScanningResources)
	gcLimit := gomemlimit.CalculateGoMemLimit(containerResources)
	gcPercent := gomemlimit.CalculateNodeScanGoGC(containerResources)

	ds := &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      DaemonSetNameForScannerSet(m.Name, scannerSetName),
			Namespace: m.Namespace,
			Labels:    labels,
			Annotations: map[string]string{
				ignoreQueryAnnotationPrefix + "mondoo-kubernetes-security-deployment-runasnonroot": ignoreAnnotationValue,
			},
		},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
					Annotations: map[string]string{
						ignoreQueryAnnotationPrefix + "mondoo-kubernetes-security-pod-runasnonroot": ignoreAnnotationValue,
					},
				},
				Spec: corev1.PodSpec{
					NodeSelector:      nodeSpec.NodeSelector,
					Affinity:          nodeSpec.Affinity.DeepCopy(),
					PriorityClassName: nodeSpec.PriorityClassName,
					// The node scanning does not use the Kubernetes API at all, therefore the service account token
					// should not be mounted at all.
					AutomountServiceAccountToken: ptr.To(false),
					Tolerations:                  nodeScannerTolerations(nodeSpec, tolerations),
					InitContainers: []corev1.Container{
						renderNodeInventoryInitContainer("", renderImage),
					},
					Containers: []corev1.Container{
						{
							Image:     image,
							Name:      "cnspec",
							Command:   cmd,
							Resources: containerResources,
							SecurityContext: &corev1.SecurityContext{
								AllowPrivilegeEscalation: ptr.To(isOpenshift),
								ReadOnlyRootFilesystem:   ptr.To(true),
								RunAsNonRoot:             ptr.To(false),
								RunAsUser:                ptr.To(int64(0)),
								Capabilities:             nodeScanCapabilities(isOpenshift),
								// RHCOS requires fully privileged mode for node scanning.
								Privileged: ptr.To(isOpenshift),
							},
							TerminationMessagePath:   "/dev/termination-log",
							TerminationMessagePolicy: corev1.TerminationMessageReadFile,
							ImagePullPolicy:          m.Spec.Scanner.Image.PullPolicyOrDefault(),
							VolumeMounts: []corev1.VolumeMount{
								{Name: "root", ReadOnly: true, MountPath: "/mnt/host/"},
								{Name: "config", ReadOnly: true, MountPath: "/etc/opt/"},
								{Name: "temp", MountPath: "/tmp"},
							},
							Env: k8s.MergeEnv(append([]corev1.EnvVar{
								{Name: "DEBUG", Value: "false"},
								{Name: "MONDOO_PROCFS", Value: "on"},
								{Name: "MONDOO_AUTO_UPDATE", Value: "false"},
								{Name: constants.MondooParallelismEnv, Value: constants.DefaultMondooParallelism},
								{Name: "GOGC", Value: gcPercent},
								{Name: "GOMEMLIMIT", Value: gcLimit},
								{Name: "NODE_NAME", ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{FieldPath: "spec.nodeName"}}},
							}, proxyEnvVars...), nodeSpec.Env),
						},
					},
					Volumes: []corev1.Volume{
						{
							Name: "root",
							VolumeSource: corev1.VolumeSource{
								HostPath: &corev1.HostPathVolumeSource{Path: "/", Type: ptr.To(corev1.HostPathUnset)},
							},
						},
						{
							Name: "config",
							VolumeSource: corev1.VolumeSource{
								Projected: &corev1.ProjectedVolumeSource{
									DefaultMode: ptr.To(corev1.ProjectedVolumeSourceDefaultMode),
									Sources: []corev1.VolumeProjection{
										{
											ConfigMap: &corev1.ConfigMapProjection{
												LocalObjectReference: corev1.LocalObjectReference{Name: ConfigMapName(m.Name)},
												Items:                []corev1.KeyToPath{{Key: nodeInventoryConfigMapKey, Path: "mondoo/inventory_template.yml"}},
											},
										},
										{
											Secret: &corev1.SecretProjection{
												LocalObjectReference: k8s.ConfigSecretRef(m),
												Items:                []corev1.KeyToPath{{Key: "config", Path: "mondoo/mondoo.yml"}},
											},
										},
									},
								},
							},
						},
						{
							Name:         "temp",
							VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}},
						},
					},
				},
			},
		},
	}

	// Add imagePullSecrets from MondooOperatorConfig
	if len(cfg.Spec.ImagePullSecrets) > 0 {
		ds.Spec.Template.Spec.ImagePullSecrets = append(
			ds.Spec.Template.Spec.ImagePullSecrets,
			cfg.Spec.ImagePullSecrets...)
	}
	if nodeAffinity := nodeSelectorAffinity(m.Spec.Nodes.LabelSelector); nodeAffinity != nil {
		affinity := ds.Spec.Template.Spec.Affinity
		if affinity == nil {
			affinity = &corev1.Affinity{}
			ds.Spec.Template.Spec.Affinity = affinity
		}
		if affinity.NodeAffinity == nil {
			affinity.NodeAffinity = &corev1.NodeAffinity{}
		}
		required := affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution
		if required == nil || len(required.NodeSelectorTerms) == 0 {
			affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution = nodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution
		} else {
			// spec.nodes.affinity (or a scanner set) already requires node terms. Terms are
			// ORed, so the labelSelector requirements are ANDed into every term to keep both.
			labelRequirements := nodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[0].MatchExpressions
			for i := range required.NodeSelectorTerms {
				required.NodeSelectorTerms[i].MatchExpressions = append(required.NodeSelectorTerms[i].MatchExpressions, labelRequirements...)
			}
		}
	}

	k8s.ApplyDaemonSetOverrides(ds, k8s.MergeJobOverrides(m.Spec.JobOverrides, m.Spec.Nodes.JobOverrides))

	return ds
}

func nodeScanCapabilities(isOpenshift bool) *corev1.Capabilities {
	caps := &corev1.Capabilities{
		Drop: []corev1.Capability{"ALL"},
	}
	// On non-OpenShift clusters the container runs as root but with all
	// capabilities dropped.  Without DAC_READ_SEARCH and SYS_PTRACE the
	// kernel blocks access to /proc entries owned by other processes.
	if !isOpenshift {
		caps.Add = []corev1.Capability{"DAC_READ_SEARCH", "SYS_PTRACE"}
	}
	return caps
}

func nodeScannerSpecForSet(nodes v1alpha2.Nodes, set *v1alpha2.NodeScannerSet) v1alpha2.Nodes {
	if set == nil {
		return nodes
	}
	if resourceRequirementsConfigured(set.Resources) {
		nodes.Resources = set.Resources
	}
	if set.NodeSelector != nil {
		nodes.NodeSelector = set.NodeSelector
	}
	if set.Affinity != nil {
		nodes.Affinity = set.Affinity
	}
	if set.Tolerations != nil {
		nodes.Tolerations = set.Tolerations
	}
	if set.PriorityClassName != "" {
		nodes.PriorityClassName = set.PriorityClassName
	}
	if len(set.Env) > 0 {
		nodes.Env = append(nodes.Env, set.Env...)
	}
	return nodes
}

func resourceRequirementsConfigured(resources corev1.ResourceRequirements) bool {
	return len(resources.Limits) > 0 || len(resources.Requests) > 0
}

func nodeScannerTolerations(nodes v1alpha2.Nodes, inherited []corev1.Toleration) []corev1.Toleration {
	if nodes.Tolerations != nil {
		return nodes.Tolerations
	}
	return inherited
}

// ConfigMap creates a ConfigMap for node scanning inventory
func ConfigMap(integrationMRN, clusterUID string, m v1alpha2.MondooAuditConfig) (*corev1.ConfigMap, error) {
	inv, err := Inventory(integrationMRN, clusterUID, m)
	if err != nil {
		return nil, err
	}
	legacyInv, err := legacyInventoryTemplate(integrationMRN, clusterUID, m)
	if err != nil {
		return nil, err
	}
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      ConfigMapName(m.Name),
			Namespace: m.Namespace,
		},
		Data: map[string]string{
			nodeInventoryConfigMapKey:       inv,
			legacyNodeInventoryConfigMapKey: legacyInv,
		},
	}, nil
}

func CronJobName(prefix, suffix string) string {
	return nodeScopedName(prefix, CronJobNameBase, suffix)
}

func DeploymentName(prefix, suffix string) string {
	return nodeScopedName(prefix, DeploymentNameBase, suffix)
}

func DaemonSetName(prefix string) string {
	return k8s.Name(prefix, DaemonSetNameBase)
}

func DaemonSetNameForScannerSet(prefix, scannerSetName string) string {
	if scannerSetName == "" {
		return DaemonSetName(prefix)
	}
	return k8s.ScopedName(prefix, DaemonSetNameBase, scannerSetName)
}

func GarbageCollectCronJobName(prefix string) string {
	return k8s.Name(prefix, GarbageCollectCronJobNameBase)
}

func ConfigMapName(prefix string) string {
	return k8s.Name(prefix, InventoryConfigMapBase)
}

func ConfigMapNameWithNode(prefix, nodeName string) string {
	return nodeScopedName(prefix, InventoryConfigMapWithNodeBase, nodeName)
}

// Inventory returns the node scan inventory with nodeInventoryNodeNamePlaceholder where
// the node name belongs.
func Inventory(integrationMRN, clusterUID string, m v1alpha2.MondooAuditConfig) (string, error) {
	return nodeInventory(integrationMRN, clusterUID, m,
		nodeInventoryNodeNamePlaceholder,
		fmt.Sprintf("//platformid.api.mondoo.app/runtime/k8s/uid/%s/node/%s", clusterUID, nodeInventoryNodeNamePlaceholder),
	)
}

// legacyInventoryTemplate returns the node scan inventory as the cnspec Go template that
// --inventory-template renders from the NODE_NAME environment variable.
func legacyInventoryTemplate(integrationMRN, clusterUID string, m v1alpha2.MondooAuditConfig) (string, error) {
	return nodeInventory(integrationMRN, clusterUID, m,
		`{{ getenv "NODE_NAME" }}`,
		fmt.Sprintf(`{{ printf "//platformid.api.mondoo.app/runtime/k8s/uid/%%s/node/%%s" "%s" (getenv "NODE_NAME")}}`, clusterUID),
	)
}

func nodeInventory(integrationMRN, clusterUID string, m v1alpha2.MondooAuditConfig, assetName, platformID string) (string, error) {
	inv := &inventory.Inventory{
		Metadata: &inventory.ObjectMeta{
			Name: "mondoo-node-inventory",
			Labels: map[string]string{
				"environment": "production",
			},
		},
		Spec: &inventory.InventorySpec{
			Assets: []*inventory.Asset{
				{
					Id:   "host",
					Name: assetName,
					Connections: []*inventory.Config{
						{
							Type:       "filesystem",
							Host:       "/mnt/host",
							PlatformId: platformID,
						},
					},
					Labels: map[string]string{
						"k8s.mondoo.com/kind": "node",
					},
					ManagedBy: mondoo.ManagedByNodesLabel(clusterUID),
				},
			},
		},
	}

	if integrationMRN != "" {
		for i := range inv.Spec.Assets {
			inv.Spec.Assets[i].Labels[constants.MondooAssetsIntegrationLabel] = integrationMRN
		}
	}

	// Add user-defined annotations first, then operator-managed annotations.
	// Operator annotations go last so they cannot be overwritten by user values.
	if len(m.Spec.Annotations) > 0 {
		for i := range inv.Spec.Assets {
			inv.Spec.Assets[i].AddAnnotations(m.Spec.Annotations)
		}
	}
	for i := range inv.Spec.Assets {
		inv.Spec.Assets[i].AddAnnotations(constants.AuditConfigAnnotations(m.Name, m.Namespace))
	}

	invBytes, err := yaml.Marshal(inv)
	if err != nil {
		return "", err
	}

	return string(invBytes), nil
}

// renderNodeInventoryInitContainer returns the init container that writes the inventory
// file of its node. Pass the node name for a CronJob, which is pinned to one node. Pass
// an empty staticNodeName for a DaemonSet, whose pods read their node name from the
// downward API when they start.
func renderNodeInventoryInitContainer(staticNodeName, image string) corev1.Container {
	// NODE_NAME ends up in the replacement side of the sed expression. That is safe because
	// a node name is an RFC 1123 subdomain (lowercase alphanumerics, "-" and "."), so it
	// cannot contain the characters sed treats specially there ("#", "&" and "\").
	render := fmt.Sprintf("sed \"s#%s#${NODE_NAME}#g\" %s > %s",
		nodeInventoryNodeNamePlaceholder,
		shellQuote(nodeInventoryTemplatePath),
		shellQuote(nodeInventoryRenderedPath),
	)
	env := []corev1.EnvVar{{
		Name: "NODE_NAME",
		ValueFrom: &corev1.EnvVarSource{
			FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "spec.nodeName"},
		},
	}}
	if staticNodeName != "" {
		env[0].ValueFrom = nil
		env[0].Value = staticNodeName
	}

	return corev1.Container{
		Name:            renderNodeInventoryContainerName,
		Image:           image,
		ImagePullPolicy: corev1.PullIfNotPresent,
		Command:         []string{"/bin/sh", "-ec", render},
		Env:             env,
		// Set the fields the API server would default. Left empty, the stored object never
		// equals the desired one, every reconcile counts as an update of the CronJob, and
		// each such update deletes the completed scan Jobs.
		TerminationMessagePath:   "/dev/termination-log",
		TerminationMessagePolicy: corev1.TerminationMessageReadFile,
		Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("10m"),
				corev1.ResourceMemory: resource.MustParse("16Mi"),
			},
			Limits: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("50m"),
				corev1.ResourceMemory: resource.MustParse("64Mi"),
			},
		},
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: ptr.To(false),
			ReadOnlyRootFilesystem:   ptr.To(true),
			RunAsNonRoot:             ptr.To(true),
			RunAsUser:                ptr.To(int64(65532)),
			Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: "config", ReadOnly: true, MountPath: "/etc/opt/"},
			{Name: "temp", MountPath: "/tmp"},
		},
	}
}

func shellQuote(arg string) string {
	if arg == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

func NodeScanningLabels(m v1alpha2.MondooAuditConfig) map[string]string {
	return map[string]string{
		"app":       "mondoo",
		"scan":      "nodes",
		"mondoo_cr": m.Name,
	}
}

func nodeSelectorAffinity(selector *metav1.LabelSelector) *corev1.NodeAffinity {
	if selector == nil || (len(selector.MatchLabels) == 0 && len(selector.MatchExpressions) == 0) {
		return nil
	}

	requirements := make([]corev1.NodeSelectorRequirement, 0, len(selector.MatchLabels)+len(selector.MatchExpressions))
	for key, value := range selector.MatchLabels {
		requirements = append(requirements, corev1.NodeSelectorRequirement{
			Key:      key,
			Operator: corev1.NodeSelectorOpIn,
			Values:   []string{value},
		})
	}
	for _, expression := range selector.MatchExpressions {
		requirements = append(requirements, corev1.NodeSelectorRequirement{
			Key:      expression.Key,
			Operator: nodeSelectorOperator(expression.Operator),
			Values:   append([]string(nil), expression.Values...),
		})
	}

	return &corev1.NodeAffinity{
		RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
			NodeSelectorTerms: []corev1.NodeSelectorTerm{
				{
					MatchExpressions: requirements,
				},
			},
		},
	}
}

func nodeSelectorOperator(operator metav1.LabelSelectorOperator) corev1.NodeSelectorOperator {
	switch operator {
	case metav1.LabelSelectorOpIn:
		return corev1.NodeSelectorOpIn
	case metav1.LabelSelectorOpNotIn:
		return corev1.NodeSelectorOpNotIn
	case metav1.LabelSelectorOpExists:
		return corev1.NodeSelectorOpExists
	case metav1.LabelSelectorOpDoesNotExist:
		return corev1.NodeSelectorOpDoesNotExist
	default:
		// Unreachable in practice: syncDaemonSet validates the selector through
		// nodeListOptions (metav1.LabelSelectorAsSelector) before building the DaemonSet,
		// and that rejects unknown operators. Keep a safe fallback for direct callers.
		// logr has no warn level; Error with a nil error is the repo's idiom for a
		// condition that should surface in monitoring without failing the reconcile.
		logger.Error(nil, "Unknown label selector operator, defaulting to In", "operator", operator)
		return corev1.NodeSelectorOpIn
	}
}

func NodeScanningLabelsForScannerSet(m v1alpha2.MondooAuditConfig, scannerSetName string) map[string]string {
	labels := NodeScanningLabels(m)
	if scannerSetName != "" {
		labels["scanner_set"] = scannerSetName
	}
	return labels
}

func scannerSetNameValue(set *v1alpha2.NodeScannerSet) string {
	if set == nil {
		return ""
	}
	return set.Name
}

func GarbageCollectCronJobLabels(m v1alpha2.MondooAuditConfig) map[string]string {
	return map[string]string{
		"app":       "mondoo",
		"gc":        "nodes",
		"mondoo_cr": m.Name,
	}
}

// nodeScopedName builds prefix+infix+nodeName and makes sure the result fits within
// k8s.ResourceNameMaxLength chars. Node names on managed Kubernetes services such as EKS
// or GKE can be very long, so if the node name doesn't fit it is replaced by a trimmed
// hash. If prefix+infix is too long to leave room for at least minNodeHashLen hash chars
// (e.g. a long MondooAuditConfig name like "mondoo-client-<integration-id>"), the prefix
// is truncated as well and the hash is computed over the full name to keep it unique.
func nodeScopedName(prefix, infix, nodeName string) string {
	base := prefix + infix
	allowedLen := k8s.ResourceNameMaxLength - len(base)
	if len(nodeName) <= allowedLen {
		return base + nodeName
	}

	if allowedLen >= minNodeHashLen {
		hash := fmt.Sprintf("%x", sha256.Sum256([]byte(nodeName)))
		return base + hash[:min(allowedLen, len(hash))]
	}

	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(base+nodeName)))
	return prefix[:k8s.ResourceNameMaxLength-len(infix)-minNodeHashLen] + infix + hash[:minNodeHashLen]
}
