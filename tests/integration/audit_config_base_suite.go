// Copyright Mondoo, Inc. 2026
// SPDX-License-Identifier: BUSL-1.1

package integration

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/suite"
	"go.uber.org/zap"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"

	mondoov2 "go.mondoo.com/mondoo-operator/api/v1alpha2"
	"go.mondoo.com/mondoo-operator/controllers/container_image"
	"go.mondoo.com/mondoo-operator/controllers/k8s_scan"
	"go.mondoo.com/mondoo-operator/controllers/nodes"
	"go.mondoo.com/mondoo-operator/controllers/resource_watcher"
	"go.mondoo.com/mondoo-operator/pkg/utils/logger"
	"go.mondoo.com/mondoo-operator/pkg/version"
	"go.mondoo.com/mondoo-operator/tests/framework/installer"
	"go.mondoo.com/mondoo-operator/tests/framework/nexus"
	"go.mondoo.com/mondoo-operator/tests/framework/nexus/assets"
	nexusK8s "go.mondoo.com/mondoo-operator/tests/framework/nexus/k8s"
	"go.mondoo.com/mondoo-operator/tests/framework/utils"
	"sigs.k8s.io/controller-runtime/pkg/log"
)

type AuditConfigBaseSuite struct {
	suite.Suite
	ctx            context.Context
	spaceClient    *nexus.Space
	integration    *nexusK8s.Integration
	testCluster    *TestCluster
	auditConfig    mondoov2.MondooAuditConfig
	installRelease bool
}

func (s *AuditConfigBaseSuite) SetupSuite() {
	zerolog.SetGlobalLevel(zerolog.InfoLevel)
	log.SetLogger(logger.NewLogger())
	s.ctx = context.Background()

	nexusClient, err := nexus.NewClient()
	s.Require().NoError(err, "Failed to create Nexus client")
	s.spaceClient, err = nexusClient.CreateSpace()
	s.Require().NoError(err, "Failed to create Nexus space")
	log.Log.Info("Created Nexus space", "space", s.spaceClient.Mrn())

	// TODO: this is only needed because the integration creation is not part of the MondooInstaller struct.
	// That code will move there once all tests are migrated to use the E2E approach.
	k8sHelper, err := utils.CreateK8sHelper()
	s.Require().NoError(err, "Failed to create K8s helper")

	ns := &corev1.Namespace{}
	s.NoError(k8sHelper.Clientset.Get(s.ctx, client.ObjectKey{Name: "kube-system"}, ns))
	integration, err := s.spaceClient.K8s.CreateIntegration("test-integration-" + string(ns.UID)).
		EnableNodesScan().
		EnableWorkloadsScan().
		Run(s.ctx)
	s.Require().NoError(err, "Failed to create k8s integration")
	s.integration = integration

	settings := installer.NewDefaultSettings().SetToken(integration.Token())
	if s.installRelease {
		settings = installer.NewReleaseSettings().SetToken(integration.Token())
	}

	s.testCluster = StartTestCluster(s.ctx, settings, s.T)
}

func (s *AuditConfigBaseSuite) TearDownSuite() {
	s.NoError(s.testCluster.UninstallOperator())
	s.NoError(s.spaceClient.Delete(s.ctx))
}

func (s *AuditConfigBaseSuite) AfterTest(suiteName, testName string) {
	if s.testCluster != nil {
		s.testCluster.GatherAllMondooLogs(testName, installer.MondooNamespace)
		s.NoError(s.testCluster.CleanupAuditConfigs())

		operatorConfig := &mondoov2.MondooOperatorConfig{
			ObjectMeta: metav1.ObjectMeta{Name: mondoov2.MondooOperatorConfigName},
		}
		s.NoErrorf(s.testCluster.K8sHelper.DeleteResourceIfExists(operatorConfig), "Failed to delete MondooOperatorConfig")

		zap.S().Info("Waiting for cleanup of the test cluster.")
		// wait for resources to be gone
		k8sScanListOpts := &client.ListOptions{Namespace: s.auditConfig.Namespace, LabelSelector: labels.SelectorFromSet(k8s_scan.CronJobLabels(s.auditConfig))}
		err := s.testCluster.K8sHelper.EnsureNoPodsPresent(k8sScanListOpts)
		s.NoErrorf(err, "Failed to wait for k8s scan pods to be gone")

		containerScanListOpts := &client.ListOptions{Namespace: s.auditConfig.Namespace, LabelSelector: labels.SelectorFromSet(container_image.CronJobLabels(s.auditConfig))}
		err = s.testCluster.K8sHelper.EnsureNoPodsPresent(containerScanListOpts)
		s.NoErrorf(err, "Failed to wait for container scan pods to be gone")

		nodeScanListOpts := &client.ListOptions{Namespace: s.auditConfig.Namespace, LabelSelector: labels.SelectorFromSet(nodes.NodeScanningLabels(s.auditConfig))}
		err = s.testCluster.K8sHelper.EnsureNoPodsPresent(nodeScanListOpts)
		s.NoErrorf(err, "Failed to wait for node scan pods to be gone")

		resourceWatcherListOpts := &client.ListOptions{Namespace: s.auditConfig.Namespace, LabelSelector: labels.SelectorFromSet(resource_watcher.DeploymentLabels(s.auditConfig))}
		err = s.testCluster.K8sHelper.EnsureNoPodsPresent(resourceWatcherListOpts)
		s.NoErrorf(err, "Failed to wait for resource watcher pods to be gone")

		zap.S().Info("Cleanup done. Cluster should be good to go for the next test.")

		s.Require().NoError(s.spaceClient.DeleteAssets(s.ctx), "Failed to delete assets in space")
		s.Require().NoError(s.integration.DeleteCiCdProjectIfExists(s.ctx), "Failed to delete CICD project for integration")

		_, err = s.testCluster.K8sHelper.Kubectl("delete", "deployments", "-n", "default", "--all", "--ignore-not-found", "--wait")
		s.Require().NoError(err, "Failed to delete all deployments in default namespace")

		_, err = s.testCluster.K8sHelper.Kubectl("delete", "pods", "-n", "default", "--all", "--ignore-not-found", "--wait")
		s.Require().NoError(err, "Failed to delete all pods")
	}
}

func (s *AuditConfigBaseSuite) testMondooAuditConfigKubernetesResources(auditConfig mondoov2.MondooAuditConfig) {
	s.auditConfig = auditConfig

	// Disable container image resolution to be able to run the k8s resources scan CronJob with a local image.
	cleanup := s.disableContainerImageResolution()
	defer cleanup()

	zap.S().Info("Create an audit config that enables only workloads scanning.")
	s.NoErrorf(
		s.testCluster.K8sHelper.Clientset.Create(s.ctx, &auditConfig),
		"Failed to create Mondoo audit config.")

	s.Require().True(s.testCluster.K8sHelper.WaitUntilMondooClientSecretExists(s.ctx, s.auditConfig.Namespace), "Mondoo SA not created")

	// K8s scan
	zap.S().Info("Make sure the Mondoo k8s resources scan CronJob is created.")
	cronJob := &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{Name: k8s_scan.CronJobName(auditConfig.Name), Namespace: auditConfig.Namespace},
	}
	err := s.testCluster.K8sHelper.ExecuteWithRetries(func() (bool, error) {
		if err := s.testCluster.K8sHelper.Clientset.Get(s.ctx, client.ObjectKeyFromObject(cronJob), cronJob); err != nil {
			return false, nil
		}
		return true, nil
	})
	s.NoError(err, "Kubernetes resources scanning CronJob was not created.")

	time.Sleep(20 * time.Second)

	cronJobLabels := k8s_scan.CronJobLabels(auditConfig)
	s.True(
		s.testCluster.K8sHelper.WaitUntilCronJobsSuccessful(utils.LabelsToLabelSelector(cronJobLabels), auditConfig.Namespace),
		"Kubernetes resources scan CronJob did not run successfully.")

	err = s.testCluster.K8sHelper.CheckForPodInStatus(&auditConfig, k8s_scan.CronJobName(auditConfig.Name))
	s.NoErrorf(err, "Couldn't find k8s scan pod in Podlist of the MondooAuditConfig Status")

	err = s.testCluster.K8sHelper.CheckForReconciledOperatorVersion(&auditConfig, version.Version)
	s.NoErrorf(err, "Couldn't find expected version in MondooAuditConfig.Status.ReconciledByOperatorVersion")

	// Verify the workloads have been sent upstream and have scores.
	workloadNames, err := s.testCluster.K8sHelper.GetWorkloadNames(s.ctx)
	s.NoError(err, "Failed to get workload names.")
	zap.S().Info("number of workload", " amount ", len(workloadNames))

	currentCronJob := &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{Name: k8s_scan.CronJobName(auditConfig.Name), Namespace: auditConfig.Namespace},
	}
	err = s.testCluster.K8sHelper.ExecuteWithRetries(func() (bool, error) {
		if err := s.testCluster.K8sHelper.Clientset.Get(s.ctx, client.ObjectKeyFromObject(currentCronJob), currentCronJob); err != nil {
			return false, nil
		}
		return true, nil
	})
	s.NoError(err, "Kubernetes resources scanning CronJob was not found.")
	s.Equal(cronJob.Spec.Schedule, currentCronJob.Spec.Schedule, "CronJob schedule was changed.")

	foundMondooAuditConfig, err := s.testCluster.K8sHelper.GetMondooAuditConfigFromCluster(auditConfig.Name, auditConfig.Namespace)
	s.NoError(err, "Failed to find MondooAuditConfig")
	s.Equal(cronJob.Spec.Schedule, foundMondooAuditConfig.Spec.KubernetesResources.Schedule, "CronJob schedule was not updated in MondooAuditConfig")

	// The number of assets from upstream is limited by paganiation.
	// In case we have more than 100 workloads, we need to call this mutlple times, with different page numbers.
	assets := s.waitForScoredAssets("Kubernetes resources", workloadNames)
	zap.S().Info("number of assets from upstream: ", len(assets))

	// TODO: the cluster name is non-deterministic currently so we cannot test for it
	nonDeterministicAssets := utils.ExcludeNonDeterministicAssets(assets)

	// TODO: this number should exclude services and the cluster asset
	srvs := &corev1.ServiceList{}
	err = s.testCluster.K8sHelper.ExecuteWithRetries(func() (bool, error) {
		if err := s.testCluster.K8sHelper.Clientset.List(s.ctx, srvs); err != nil {
			return false, nil
		}
		return true, nil
	})
	s.NoError(err, "Failed to list Kubernetes Services")
	s.Equalf(len(assets)-1-len(srvs.Items), len(nonDeterministicAssets), "Cluster and/or Services assets were sent upstream.")

	assetNames := utils.AssetNames(nonDeterministicAssets)
	s.ElementsMatchf(workloadNames, assetNames, "Workloads were not sent upstream.")

	s.AssetsNotUnscored(assets)

	status, err := s.integration.GetStatus(s.ctx)
	s.NoError(err, "Failed to get status")
	s.Equal("ACTIVE", status)
}

func (s *AuditConfigBaseSuite) testMondooAuditConfigContainersWithScanCache(auditConfig mondoov2.MondooAuditConfig) {
	auditConfig.Spec.Containers.ScanCache = &mondoov2.ScanCacheConfig{
		Enable: true,
	}

	pauseLabel := "app.kubernetes.io/name=pause"
	_, err := s.testCluster.K8sHelper.Kubectl("run", "-n", "default", "pause-cache", "--image", "registry.k8s.io/pause:3.10", "-l", pauseLabel)
	s.Require().NoError(err, "Failed to create pause pod.")
	defer func() {
		_, _ = s.testCluster.K8sHelper.Kubectl("delete", "pod", "-n", "default", "pause-cache")
	}()
	s.True(s.testCluster.K8sHelper.IsPodReady(pauseLabel, "default"), "pause pod is not ready")

	s.auditConfig = auditConfig

	cleanup := s.disableContainerImageResolution()
	defer cleanup()

	zap.S().Info("Create an audit config that enables container scanning with scan cache.")
	s.NoErrorf(
		s.testCluster.K8sHelper.Clientset.Create(s.ctx, &auditConfig),
		"Failed to create Mondoo audit config.")

	// Verify the CronJob is created
	cronJob := &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{Name: container_image.CronJobName(auditConfig.Name), Namespace: auditConfig.Namespace},
	}
	err = s.testCluster.K8sHelper.ExecuteWithRetries(func() (bool, error) {
		if err := s.testCluster.K8sHelper.Clientset.Get(s.ctx, client.ObjectKeyFromObject(cronJob), cronJob); err != nil {
			return false, nil
		}
		return true, nil
	})
	s.NoError(err, "Container image scanning CronJob was not created.")

	// Wait for the scan to complete successfully
	cronJobLabels := container_image.CronJobLabels(auditConfig)
	s.True(
		s.testCluster.K8sHelper.WaitUntilCronJobsSuccessful(utils.LabelsToLabelSelector(cronJobLabels), auditConfig.Namespace),
		"Container image scan CronJob with scan cache did not run successfully.")
}

func (s *AuditConfigBaseSuite) testMondooAuditConfigContainers(auditConfig mondoov2.MondooAuditConfig) {
	pauseLabel := "app.kubernetes.io/name=pause"
	_, err := s.testCluster.K8sHelper.Kubectl("run", "-n", "default", "pause", "--image", "registry.k8s.io/pause:3.10", "-l", pauseLabel)
	s.Require().NoError(err, "Failed to create pause pod.")
	busyboxLabel := "app.kubernetes.io/name=busybox"
	_, err = s.testCluster.K8sHelper.Kubectl("run", "-n", "default", "busybox", "--image", "registry.k8s.io/e2e-test-images/busybox:1.36.1-1", "-l", busyboxLabel, "--command", "--", "sleep", "3600")
	s.Require().NoError(err, "Failed to create busybox pod.")

	s.True(s.testCluster.K8sHelper.IsPodReady(pauseLabel, "default"), "pause pod is not ready")
	s.True(s.testCluster.K8sHelper.IsPodReady(busyboxLabel, "default"), "busybox pod is not ready")
	s.auditConfig = auditConfig

	// Disable container image resolution to be able to run the k8s resources scan CronJob with a local image.
	cleanup := s.disableContainerImageResolution()
	defer cleanup()

	zap.S().Info("Create an audit config that enables only workloads scanning.")
	s.NoErrorf(
		s.testCluster.K8sHelper.Clientset.Create(s.ctx, &auditConfig),
		"Failed to create Mondoo audit config.")

	// Get the available container images at the time the cronjob is created.
	pods := &corev1.PodList{}
	s.NoError(s.testCluster.K8sHelper.Clientset.List(s.ctx, pods), "Failed to list pods")

	// K8s container image scan
	zap.S().Info("Make sure the Mondoo k8s container image scan CronJob is created.")
	cronJob := &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{Name: container_image.CronJobName(auditConfig.Name), Namespace: auditConfig.Namespace},
	}
	err = s.testCluster.K8sHelper.ExecuteWithRetries(func() (bool, error) {
		if err := s.testCluster.K8sHelper.Clientset.Get(s.ctx, client.ObjectKeyFromObject(cronJob), cronJob); err != nil {
			return false, nil
		}
		return true, nil
	})
	s.NoError(err, "Kubernetes container image scanning CronJob was not created.")

	cronJobLabels := container_image.CronJobLabels(auditConfig)
	s.True(
		s.testCluster.K8sHelper.WaitUntilCronJobsSuccessful(utils.LabelsToLabelSelector(cronJobLabels), auditConfig.Namespace),
		"Kubernetes container image scan CronJob did not run successfully.")

	err = s.testCluster.K8sHelper.CheckForPodInStatus(&auditConfig, container_image.CronJobName(auditConfig.Name))
	s.NoErrorf(err, "Couldn't find container image scan pod in Podlist of the MondooAuditConfig Status")

	err = s.testCluster.K8sHelper.CheckForReconciledOperatorVersion(&auditConfig, version.Version)
	s.NoErrorf(err, "Couldn't find expected version in MondooAuditConfig.Status.ReconciledByOperatorVersion")

	containerImages, err := utils.ContainerImages(pods.Items, auditConfig)
	s.NoError(err, "Failed to get container image names")

	currentCronJob := &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{Name: container_image.CronJobName(auditConfig.Name), Namespace: auditConfig.Namespace},
	}
	err = s.testCluster.K8sHelper.ExecuteWithRetries(func() (bool, error) {
		if err := s.testCluster.K8sHelper.Clientset.Get(s.ctx, client.ObjectKeyFromObject(currentCronJob), currentCronJob); err != nil {
			return false, nil
		}
		return true, nil
	})
	s.NoError(err, "Kubernetes container scanning CronJob was not found.")
	s.Equal(cronJob.Spec.Schedule, currentCronJob.Spec.Schedule, "CronJob schedule was changed.")

	foundMondooAuditConfig, err := s.testCluster.K8sHelper.GetMondooAuditConfigFromCluster(auditConfig.Name, auditConfig.Namespace)
	s.NoError(err, "Failed to find MondooAuditConfig")
	s.Equal(cronJob.Spec.Schedule, foundMondooAuditConfig.Spec.Containers.Schedule, "CronJob schedule was not updated in MondooAuditConfig")

	// Verify the container images have been sent upstream and have scores.
	// The number of assets from upstream is limited by paganiation.
	// In case we have more than 100 workloads, we need to call this mutlple times, with different page numbers.
	assets := s.waitForScoredAssets("container images", containerImages)

	assetNames := utils.AssetNames(assets)
	s.Subset(assetNames, containerImages, "Container images were not sent upstream.")

	s.AssetsNotUnscored(assets)

	status, err := s.integration.GetStatus(s.ctx)
	s.NoError(err, "Failed to get status")
	s.Equal("ACTIVE", status)
}

func (s *AuditConfigBaseSuite) testMondooAuditConfigNodesCronjobs(auditConfig mondoov2.MondooAuditConfig) {
	s.auditConfig = auditConfig

	// Disable container image resolution to be able to run the k8s resources scan CronJob with a local image.
	cleanup := s.disableContainerImageResolution()
	defer cleanup()

	zap.S().Info("Create an audit config that enables only nodes scanning.")
	s.NoErrorf(
		s.testCluster.K8sHelper.Clientset.Create(s.ctx, &auditConfig),
		"Failed to create Mondoo audit config.")

	s.Require().True(s.testCluster.K8sHelper.WaitUntilMondooClientSecretExists(s.ctx, s.auditConfig.Namespace), "Mondoo SA not created")

	zap.S().Info("Verify the nodes scanning cron jobs are created.")

	cronJobs := &batchv1.CronJobList{}
	cronJobLabels := nodes.NodeScanningLabels(auditConfig)

	// List only the CronJobs in the namespace of the MondooAuditConfig and only the ones that exactly match our labels.
	listOpts := &client.ListOptions{Namespace: auditConfig.Namespace, LabelSelector: labels.SelectorFromSet(cronJobLabels)}

	nodeList := &corev1.NodeList{}
	s.NoError(s.testCluster.K8sHelper.Clientset.List(s.ctx, nodeList))

	// Verify the amount of CronJobs created is equal to the amount of nodes
	err := s.testCluster.K8sHelper.ExecuteWithRetries(func() (bool, error) {
		s.NoError(s.testCluster.K8sHelper.Clientset.List(s.ctx, cronJobs, listOpts))
		if len(nodeList.Items) == len(cronJobs.Items) {
			return true, nil
		}
		return false, nil
	})
	s.NoErrorf(
		err,
		"The amount of node scanning CronJobs is not equal to the amount of cluster nodes. expected: %d; actual: %d",
		len(nodeList.Items), len(cronJobs.Items))

	for _, c := range cronJobs.Items {
		found := false
		for _, n := range nodeList.Items {
			if n.Name == c.Spec.JobTemplate.Spec.Template.Spec.NodeName {
				found = true
			}
		}
		s.Truef(found, "CronJob %s/%s does not have a corresponding cluster node.", c.Namespace, c.Name)
	}

	// Make sure we have 1 successful run for each CronJob
	selector := utils.LabelsToLabelSelector(cronJobLabels)
	s.True(s.testCluster.K8sHelper.WaitUntilCronJobsSuccessful(selector, auditConfig.Namespace), "Not all CronJobs have run successfully.")

	// Log any /proc permission errors from node scan pods for visibility.
	// Some /proc entries remain restricted even with DAC_READ_SEARCH and SYS_PTRACE,
	// so we log rather than fail — the real validation is that scans complete and produce scores.
	nodeScanLogs, err := s.testCluster.K8sHelper.GetPodLogsByLabel(auditConfig.Namespace, selector)
	if err == nil {
		for _, line := range strings.Split(strings.ToLower(nodeScanLogs), "\n") {
			if strings.Contains(line, "/proc") {
				for _, errStr := range []string{"permission denied", "access denied", "operation not permitted"} {
					if strings.Contains(line, errStr) {
						zap.S().Warnf("Node scan /proc error (may be benign): %s", line)
						break
					}
				}
			}
		}
	}

	for _, node := range nodeList.Items {
		cronJobName := nodes.CronJobName(auditConfig.Name, node.Name)
		err := s.testCluster.K8sHelper.CheckForPodInStatus(&auditConfig, cronJobName)
		s.NoErrorf(err, "Couldn't find NodeScan Pod for node "+node.Name+" in Podlist of the MondooAuditConfig Status")
	}

	err = s.testCluster.K8sHelper.CheckForReconciledOperatorVersion(&auditConfig, version.Version)
	s.NoErrorf(err, "Couldn't find expected version in MondooAuditConfig.Status.ReconciledByOperatorVersion")

	// Verify nodes are sent upstream and have scores.
	nodes := &corev1.NodeList{}
	s.NoError(s.testCluster.K8sHelper.Clientset.List(s.ctx, nodes))

	nodeNames := make([]string, 0, len(nodes.Items))
	for _, node := range nodes.Items {
		nodeNames = append(nodeNames, node.Name)
	}

	currentCronJobs := &batchv1.CronJobList{}
	err = s.testCluster.K8sHelper.ExecuteWithRetries(func() (bool, error) {
		s.NoError(s.testCluster.K8sHelper.Clientset.List(s.ctx, currentCronJobs, listOpts))
		if len(nodeList.Items) == len(currentCronJobs.Items) {
			return true, nil
		}
		return false, nil
	})
	s.NoError(err, "Kubernetes node scanning CronJob was not found.")
	s.Equal(cronJobs.Items[0].Spec.Schedule, currentCronJobs.Items[0].Spec.Schedule, "CronJob schedule was changed.")

	foundMondooAuditConfig, err := s.testCluster.K8sHelper.GetMondooAuditConfigFromCluster(auditConfig.Name, auditConfig.Namespace)
	s.NoError(err, "Failed to find MondooAuditConfig")
	s.Equal(cronJobs.Items[0].Spec.Schedule, foundMondooAuditConfig.Spec.Nodes.Schedule, "CronJob schedule was not updated in MondooAuditConfig")

	// Poll for assets to appear upstream and be scored. Scoring is asynchronous,
	// so we poll until assets are both present and scored.
	zap.S().Info("Waiting for node scan results to appear and be scored upstream.")
	nodeNameSet := make(map[string]struct{}, len(nodeNames))
	for _, n := range nodeNames {
		nodeNameSet[n] = struct{}{}
	}

	var nodeAssets []assets.AssetWithScore
	err = s.testCluster.K8sHelper.ExecuteWithRetries(func() (bool, error) {
		allAssets, listErr := s.spaceClient.ListAssetsWithScores(s.ctx)
		if listErr != nil {
			zap.S().Infof("Failed to list assets: %v", listErr)
			return false, nil
		}
		nodeAssets = nil
		for _, asset := range allAssets {
			if _, ok := nodeNameSet[asset.Name]; ok {
				nodeAssets = append(nodeAssets, asset)
			}
		}
		if len(nodeAssets) != len(nodeNames) {
			zap.S().Infof("Expected %d node assets but found %d, retrying...", len(nodeNames), len(nodeAssets))
			return false, nil
		}
		for _, asset := range nodeAssets {
			if reason := assetNotFullyScored(asset); reason != "" {
				zap.S().Infof("Asset %s is %s, retrying...", asset.Name, reason)
				return false, nil
			}
		}
		return true, nil
	})
	s.NoError(err, "Node assets were not scored in time")
	s.ElementsMatch(utils.AssetNames(nodeAssets), nodeNames, "Node names do not match")
	s.AssetsNotUnscored(nodeAssets)

	status, err := s.integration.GetStatus(s.ctx)
	s.NoError(err, "Failed to get status")
	s.Equal("ACTIVE", status)
}

func (s *AuditConfigBaseSuite) testMondooAuditConfigResourceWatcher(auditConfig mondoov2.MondooAuditConfig) {
	s.auditConfig = auditConfig

	// Disable container image resolution to be able to run with a local image.
	cleanup := s.disableContainerImageResolution()
	defer cleanup()

	zap.S().Info("Create an audit config that enables the resource watcher.")
	s.NoErrorf(
		s.testCluster.K8sHelper.Clientset.Create(s.ctx, &auditConfig),
		"Failed to create Mondoo audit config.")

	s.Require().True(s.testCluster.K8sHelper.WaitUntilMondooClientSecretExists(s.ctx, s.auditConfig.Namespace), "Mondoo SA not created")

	// Wait for resource watcher deployment to be created.
	zap.S().Info("Make sure the resource watcher Deployment is created.")
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: resource_watcher.DeploymentName(auditConfig.Name), Namespace: auditConfig.Namespace},
	}
	err := s.testCluster.K8sHelper.ExecuteWithRetries(func() (bool, error) {
		if err := s.testCluster.K8sHelper.Clientset.Get(s.ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
			return false, nil
		}
		return true, nil
	})
	s.NoError(err, "Resource watcher Deployment was not created.")

	// Wait for the resource watcher pod to be ready.
	zap.S().Info("Waiting for resource watcher pod to be ready.")
	labelSelector := utils.LabelsToLabelSelector(resource_watcher.DeploymentLabels(auditConfig))
	s.True(s.testCluster.K8sHelper.IsPodReady(labelSelector, auditConfig.Namespace), "Resource watcher pod is not ready.")

	// Wait for good condition.
	err = s.testCluster.K8sHelper.WaitForGoodCondition(&auditConfig, mondoov2.ResourceWatcherDegraded)
	s.NoError(err, "Resource watcher condition is degraded.")

	err = s.testCluster.K8sHelper.CheckForPodInStatus(&auditConfig, "resource-watcher")
	s.NoErrorf(err, "Couldn't find resource-watcher pod in Podlist of the MondooAuditConfig Status")

	err = s.testCluster.K8sHelper.CheckForReconciledOperatorVersion(&auditConfig, version.Version)
	s.NoErrorf(err, "Couldn't find expected version in MondooAuditConfig.Status.ReconciledByOperatorVersion")

	// Trigger a resource change to make the watcher scan.
	zap.S().Info("Creating a test deployment to trigger the resource watcher.")
	_, _ = s.testCluster.K8sHelper.Kubectl("delete", "deployment", "nginx-test", "-n", "default", "--ignore-not-found")
	_, err = s.testCluster.K8sHelper.Kubectl("create", "deployment", "nginx-test", "--image=nginx:latest", "-n", "default")
	s.Require().NoError(err, "Failed to create test deployment.")

	// Poll for assets to appear upstream and be scored. The resource watcher needs time
	// to detect the change, debounce, scan, and upload results. Scoring is also asynchronous,
	// so we poll until assets are both present and scored.
	scoredAssets := s.waitForScoredAssets("resource watcher", nil)

	s.AssetsNotUnscored(scoredAssets)

	status, err := s.integration.GetStatus(s.ctx)
	s.NoError(err, "Failed to get status")
	s.Equal("ACTIVE", status)
}

func (s *AuditConfigBaseSuite) testMondooAuditConfigAllDisabled(auditConfig mondoov2.MondooAuditConfig) {
	s.auditConfig = auditConfig
	// Disable image resolution so locally-built container images can be used.
	// Otherwise, mondoo-operator will try to resolve the locally-built container
	// images, and fail because they haven't been pushed publicly.
	operatorConfig := &mondoov2.MondooOperatorConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name: mondoov2.MondooOperatorConfigName,
		},
		Spec: mondoov2.MondooOperatorConfigSpec{
			SkipContainerResolution: true,
		},
	}
	s.Require().NoErrorf(
		s.testCluster.K8sHelper.Clientset.Create(s.ctx, operatorConfig), "Failed to create MondooOperatorConfig")

	// Enable nothing
	zap.S().Info("Create an audit config that enables nothing.")
	s.NoErrorf(
		s.testCluster.K8sHelper.Clientset.Create(s.ctx, &s.auditConfig),
		"Failed to create Mondoo audit config.")

	err := s.testCluster.K8sHelper.CheckForReconciledOperatorVersion(&s.auditConfig, version.Version)
	s.NoErrorf(err, "Couldn't find expected version in MondooAuditConfig.Status.ReconciledByOperatorVersion")

	status, err := s.integration.GetStatus(s.ctx)
	s.NoError(err, "Failed to get status")
	s.Equal("ACTIVE", status)
}

// disableContainerImageResolution Creates a MondooOperatorConfig that disables container image resolution. This is needed
// in order to be able to execute the integration tests with local images. A function is returned that will cleanup the
// operator config that was created. It is advised to call it with defer such that the operator config is always deleted
// regardless of the test outcome.
func (s *AuditConfigBaseSuite) disableContainerImageResolution() func() {
	operatorConfig := &mondoov2.MondooOperatorConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name: mondoov2.MondooOperatorConfigName,
		},
		Spec: mondoov2.MondooOperatorConfigSpec{
			SkipContainerResolution: true,
		},
	}
	s.Require().NoErrorf(
		s.testCluster.K8sHelper.Clientset.Create(s.ctx, operatorConfig), "Failed to create MondooOperatorConfig")

	return func() {
		// Bring back the default image resolution behavior
		s.NoErrorf(
			s.testCluster.K8sHelper.Clientset.Delete(s.ctx, operatorConfig),
			"Failed to restore container resolution in MondooOperatorConfig")
	}
}

var (
	defaultK8sPolicyMrns = []string{
		"//policy.api.mondoo.app/policies/mondoo-kubernetes-best-practices",
		"//policy.api.mondoo.app/policies/mondoo-kubernetes-security",
	}
	defaultK8sNodePolicyMrns = []string{
		"//policy.api.mondoo.app/policies/mondoo-kubernetes-security",
		"//policy.api.mondoo.app/policies/mondoo-linux-security",
	}
	defaultOsPolicyMrns = []string{
		"//policy.api.mondoo.app/policies/mondoo-linux-security",
	}
)

// isScorableAsset reports whether an asset is expected to carry a score upstream.
// Scratch containers are not scored, and cluster, namespace and service assets have no
// policies enabled, so they are always unscored.
func isScorableAsset(asset assets.AssetWithScore) bool {
	switch asset.Platform.Name {
	case "scratch", "k8s-cluster", "k8s-namespace", "k8s-service":
		return false
	}
	return true
}

// requiredPolicyMrns returns the default policies that must score an asset.
func requiredPolicyMrns(asset assets.AssetWithScore) []string {
	if strings.Contains(asset.Platform.Name, "k8s") {
		return defaultK8sPolicyMrns
	}
	if strings.Contains(asset.Name, "pause") || strings.Contains(asset.Name, "busybox") || strings.Contains(asset.Name, "k3d") || asset.Platform.Runtime == "docker-image" {
		return defaultOsPolicyMrns
	}
	return defaultK8sNodePolicyMrns
}

// scoredPolicyMrns returns the MRNs of the policies that scored an asset.
func scoredPolicyMrns(asset assets.AssetWithScore) []string {
	scored := []string{}
	for _, p := range asset.PolicyScores {
		if p.Grade != "U" {
			scored = append(scored, p.Mrn)
		}
	}
	return scored
}

// missingPolicyMrns returns the required policies that have not scored an asset yet.
func missingPolicyMrns(asset assets.AssetWithScore) []string {
	scored := scoredPolicyMrns(asset)
	missing := []string{}
	for _, mrn := range requiredPolicyMrns(asset) {
		if !slices.Contains(scored, mrn) {
			missing = append(missing, mrn)
		}
	}
	return missing
}

// assetNotFullyScored reports why a scorable asset is not done being scored upstream, or ""
// when it is. Upstream fills in an asset's grade and its policy scores separately, so an
// asset can carry a grade while its policy scores are still pending.
func assetNotFullyScored(asset assets.AssetWithScore) string {
	if !isScorableAsset(asset) {
		return ""
	}
	if asset.Grade == "U" || asset.Grade == "" {
		return "not scored yet"
	}
	if missing := missingPolicyMrns(asset); len(missing) > 0 {
		return fmt.Sprintf("not scored by %v yet", missing)
	}
	return ""
}

// waitForScoredAssets lists the assets of the space until every name in expectedNames is
// present and every scorable asset is scored by its required policies, and returns the
// final list. Uploading and scoring happen asynchronously upstream after the scan Job
// completes, so a single list right after it races both. "what" names the scan for log
// and failure messages.
func (s *AuditConfigBaseSuite) waitForScoredAssets(what string, expectedNames []string) []assets.AssetWithScore {
	zap.S().Infof("Waiting for the %s scan results to appear and be scored upstream.", what)
	var scoredAssets []assets.AssetWithScore
	err := s.testCluster.K8sHelper.ExecuteWithRetries(func() (bool, error) {
		var listErr error
		scoredAssets, listErr = s.spaceClient.ListAssetsWithScores(s.ctx)
		if listErr != nil {
			zap.S().Infof("Failed to list assets: %v", listErr)
			return false, nil
		}
		if len(scoredAssets) == 0 {
			zap.S().Info("No assets found upstream yet, retrying...")
			return false, nil
		}
		names := utils.AssetNames(scoredAssets)
		for _, name := range expectedNames {
			if !slices.Contains(names, name) {
				zap.S().Infof("Found %d assets upstream but %s is not there yet, retrying...", len(scoredAssets), name)
				return false, nil
			}
		}
		for _, asset := range scoredAssets {
			if reason := assetNotFullyScored(asset); reason != "" {
				zap.S().Infof("Found %d assets upstream but %q is %s, retrying...", len(scoredAssets), asset.Name, reason)
				return false, nil
			}
		}
		zap.S().Infof("Found %d scored assets upstream", len(scoredAssets))
		return true, nil
	})
	s.NoErrorf(err, "Assets of the %s scan were not sent upstream or not scored in time.", what)
	return scoredAssets
}

// AssetsNotUnscored checks that every scorable asset has a grade and is scored by its
// required default policies. Other policies that the platform enables by default for new
// spaces may score the asset as well; they are logged, not treated as failures.
func (s *AuditConfigBaseSuite) AssetsNotUnscored(assets []assets.AssetWithScore) {
	for _, asset := range assets {
		if !isScorableAsset(asset) {
			continue
		}
		if asset.Grade == "U" || asset.Grade == "" {
			zap.S().Infof("Asset %s has no score", asset.Name)
		}
		s.NotEqualf("U", asset.Grade, "Asset %s should not be unscored", asset.Name)

		scored := scoredPolicyMrns(asset)
		required := requiredPolicyMrns(asset)
		s.Emptyf(missingPolicyMrns(asset), "Asset %s should be scored by the default policies %v, scored by %v", asset.Name, required, scored)
		for _, mrn := range scored {
			if !slices.Contains(required, mrn) {
				zap.S().Infof("Asset %s is also scored by %s", asset.Name, mrn)
			}
		}
	}
}

func (s *AuditConfigBaseSuite) CiCdJobNotUnscored(assets []nexusK8s.CiCdJob) {
	for _, asset := range assets {
		s.NotEqualf("U", asset.Grade, "CI/CD job %s should not be unscored", asset.Name)
	}
}
