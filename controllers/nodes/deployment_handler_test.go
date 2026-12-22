// Copyright Mondoo, Inc. 2026
// SPDX-License-Identifier: BUSL-1.1

package nodes

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/suite"
	"go.mondoo.com/mondoo-operator/api/v1alpha2"
	"go.mondoo.com/mondoo-operator/pkg/client/mondooclient"
	"go.mondoo.com/mondoo-operator/pkg/constants"
	"go.mondoo.com/mondoo-operator/pkg/utils/k8s"
	"go.mondoo.com/mondoo-operator/pkg/utils/mondoo"
	fakeMondoo "go.mondoo.com/mondoo-operator/pkg/utils/mondoo/fake"
	"go.mondoo.com/mondoo-operator/tests/framework/utils"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const testNamespace = "mondoo-operator"

type DeploymentHandlerSuite struct {
	suite.Suite
	ctx                    context.Context
	scheme                 *runtime.Scheme
	containerImageResolver mondoo.ContainerImageResolver

	auditConfig       v1alpha2.MondooAuditConfig
	fakeClientBuilder *fake.ClientBuilder
}

func (s *DeploymentHandlerSuite) SetupSuite() {
	s.ctx = context.Background()
	s.scheme = clientgoscheme.Scheme
	s.Require().NoError(v1alpha2.AddToScheme(s.scheme))
	s.containerImageResolver = fakeMondoo.NewNoOpContainerImageResolver()
}

func (s *DeploymentHandlerSuite) BeforeTest(suiteName, testName string) {
	s.auditConfig = utils.DefaultAuditConfig(testNamespace, false, false, true)
	s.fakeClientBuilder = fake.NewClientBuilder()
	s.seedKubeSystemNamespace()
}

func (s *DeploymentHandlerSuite) TestReconcile_CreateConfigMap() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	cfgMap := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: ConfigMapName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace,
	}}
	s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(cfgMap), cfgMap))

	cfgMapExpected, err := ConfigMap("", testClusterUID, s.auditConfig)
	s.Require().NoError(err)
	s.Equal(cfgMapExpected.Data, cfgMap.Data)
}

func (s *DeploymentHandlerSuite) TestReconcile_CreateConfigMapWithIntegrationMRN() {
	const testIntegrationMRN = "//test-integration-MRN"

	s.seedNodes()

	sa, err := json.Marshal(mondooclient.ServiceAccountCredentials{Mrn: "test-mrn"}) //nolint:gosec
	s.NoError(err)

	s.auditConfig.Spec.ConsoleIntegration.Enable = true
	credsWithIntegration := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      utils.MondooClientSecret,
			Namespace: testNamespace,
		},
		Data: map[string][]byte{
			constants.MondooCredsSecretIntegrationMRNKey: []byte(testIntegrationMRN),
			constants.MondooCredsSecretServiceAccountKey: sa,
		},
	}
	s.fakeClientBuilder = s.fakeClientBuilder.WithObjects(credsWithIntegration)

	d := s.createDeploymentHandler()
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	cfgMap := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: ConfigMapName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace,
	}}
	s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(cfgMap), cfgMap))

	cfgMapExpected, err := ConfigMap(testIntegrationMRN, testClusterUID, s.auditConfig)
	s.Require().NoError(err)
	s.Equal(cfgMapExpected.Data, cfgMap.Data)
}

func (s *DeploymentHandlerSuite) TestReconcile_UpdateConfigMap() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	nodes := &corev1.NodeList{}
	s.NoError(d.KubeClient.List(s.ctx, nodes))

	cfgMap, err := ConfigMap("", testClusterUID, s.auditConfig)
	s.Require().NoError(err)
	cfgMap.Data["inventory"] = ""
	s.NoError(d.KubeClient.Create(s.ctx, cfgMap))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	cfgMap = &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: ConfigMapName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace,
	}}
	s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(cfgMap), cfgMap))

	cfgMapExpected, err := ConfigMap("", testClusterUID, s.auditConfig)
	s.Require().NoError(err)
	s.Equal(cfgMapExpected.Data, cfgMap.Data)
}

func (s *DeploymentHandlerSuite) TestReconcile_CronJob_SyncsSharedConfigMapOnce() {
	s.seedNodes()
	countingClient := &countingClient{
		Client:        s.fakeClientBuilder.Build(),
		configMapGets: map[string]int{},
	}
	d := s.createDeploymentHandlerWithClient(countingClient)
	s.NoError(d.KubeClient.Create(s.ctx, &s.auditConfig))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	s.Equal(1, countingClient.configMapGetCount(s.auditConfig.Namespace, ConfigMapName(s.auditConfig.Name)))
}

func (s *DeploymentHandlerSuite) TestReconcile_Deployment_SyncsSharedConfigMapOnce() {
	s.seedNodes()
	s.auditConfig.Spec.Nodes.Style = v1alpha2.NodeScanStyle_Deployment // TODO: Change to DaemonSet (no effect on reconcile logic)

	countingClient := &countingClient{
		Client:        s.fakeClientBuilder.Build(),
		configMapGets: map[string]int{},
	}
	d := s.createDeploymentHandlerWithClient(countingClient)
	s.NoError(d.KubeClient.Create(s.ctx, &s.auditConfig))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	s.Equal(1, countingClient.configMapGetCount(s.auditConfig.Namespace, ConfigMapName(s.auditConfig.Name)))
}

func (s *DeploymentHandlerSuite) TestReconcile_CronJob_CleanConfigMapsForDeletedNodes() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	// Reconcile to create the initial cron jobs
	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	nodes := &corev1.NodeList{}
	s.NoError(d.KubeClient.List(s.ctx, nodes))

	// Delete one node
	s.NoError(d.KubeClient.Delete(s.ctx, &nodes.Items[1]))

	// Reconcile again to delete the cron job for the deleted node
	result, err = d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	configMaps := &corev1.ConfigMapList{}
	s.NoError(d.KubeClient.List(s.ctx, configMaps))

	s.Equal(1, len(configMaps.Items))

	cfgMap := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: ConfigMapName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace,
	}}
	s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(cfgMap), cfgMap))

	cfgMapExpected, err := ConfigMap("", testClusterUID, s.auditConfig)
	s.Require().NoError(err)
	s.Equal(cfgMapExpected.Data, cfgMap.Data)
}

func (s *DeploymentHandlerSuite) TestReconcile_Deployment_CleanConfigMapsForDeletedNodes() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	s.auditConfig.Spec.Nodes.Style = v1alpha2.NodeScanStyle_Deployment // TODO: Change to DaemonSet (no effect on reconcile logic)
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	// Reconcile to create the initial cron jobs
	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	nodes := &corev1.NodeList{}
	s.NoError(d.KubeClient.List(s.ctx, nodes))

	// Delete one node
	s.NoError(d.KubeClient.Delete(s.ctx, &nodes.Items[1]))

	// Reconcile again to delete the cron job for the deleted node
	result, err = d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	configMaps := &corev1.ConfigMapList{}
	s.NoError(d.KubeClient.List(s.ctx, configMaps))

	s.Equal(1, len(configMaps.Items))

	cfgMap := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: ConfigMapName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace,
	}}
	s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(cfgMap), cfgMap))

	cfgMapExpected, err := ConfigMap("", testClusterUID, s.auditConfig)
	s.Require().NoError(err)
	s.Equal(cfgMapExpected.Data, cfgMap.Data)
}

func (s *DeploymentHandlerSuite) TestReconcile_CreateCronJobs() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	nodes := &corev1.NodeList{}
	s.NoError(d.KubeClient.List(s.ctx, nodes))

	image, err := s.containerImageResolver.CnspecImage(
		s.auditConfig.Spec.Scanner.Image.Name, s.auditConfig.Spec.Scanner.Image.Tag, s.auditConfig.Spec.Scanner.Image.Digest, false)
	s.NoError(err)

	for _, n := range nodes.Items {
		cj := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: CronJobName(s.auditConfig.Name, n.Name), Namespace: s.auditConfig.Namespace}}
		s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(cj), cj))

		cjExpected := CronJob(image, constants.BusyBoxImage, n, &s.auditConfig, false, v1alpha2.MondooOperatorConfig{})
		// Make sure the env vars for both are sorted
		utils.SortEnvVars(cjExpected.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Env)
		utils.SortEnvVars(cj.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Env)
		s.Equal(cjExpected.Spec, cj.Spec)
	}

	// Verify node garbage collection cronjob does not exist (removed in simplification)
	gcCj := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: GarbageCollectCronJobName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace}}
	s.Error(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(gcCj), gcCj))
}

func (s *DeploymentHandlerSuite) TestReconcile_CronJobUsesResolvedRenderImage() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	d.MondooOperatorConfig = &v1alpha2.MondooOperatorConfig{Spec: v1alpha2.MondooOperatorConfigSpec{
		SkipContainerResolution: true,
	}}
	d.ContainerImageResolver = &fakeMondoo.ContainerImageResolverMock{
		CnspecImageFunc: func(userImage, userTag, userDigest string, skipResolveImage bool) (string, error) {
			return "registry.example.com/cnspec:13-rootless", nil
		},
		ContainerImageFunc: func(ctx context.Context, image string, skipResolveImage bool) (string, error) {
			s.Equal(constants.BusyBoxImage, image)
			s.True(skipResolveImage)
			return "registry.example.com/dockerhub/library/busybox:1.36", nil
		},
	}

	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	nodes := &corev1.NodeList{}
	s.NoError(d.KubeClient.List(s.ctx, nodes))
	for _, n := range nodes.Items {
		cj := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: CronJobName(s.auditConfig.Name, n.Name), Namespace: s.auditConfig.Namespace}}
		s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(cj), cj))
		s.Len(cj.Spec.JobTemplate.Spec.Template.Spec.InitContainers, 1)
		s.Equal("registry.example.com/dockerhub/library/busybox:1.36", cj.Spec.JobTemplate.Spec.Template.Spec.InitContainers[0].Image)
	}
}

func (s *DeploymentHandlerSuite) TestReconcile_LongAuditConfigName() {
	for _, style := range []v1alpha2.NodeScanStyle{v1alpha2.NodeScanStyle_CronJob, v1alpha2.NodeScanStyle_DaemonSet} {
		s.Run(string(style), func() {
			s.BeforeTest("", "")
			s.seedNodes()
			d := s.createDeploymentHandler()
			// The console names MondooAuditConfigs "mondoo-client-<integration-id>"
			s.auditConfig.Name = "mondoo-client-3kdilqnrrrnl6jafhvbvtpwv0er"
			s.auditConfig.Spec.Nodes.Style = style
			mondooAuditConfig := &s.auditConfig
			s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

			result, err := d.Reconcile(s.ctx)
			s.NoError(err)
			s.True(result.IsZero())

			if style == v1alpha2.NodeScanStyle_CronJob {
				cronJobs := &batchv1.CronJobList{}
				s.NoError(d.KubeClient.List(s.ctx, cronJobs))
				s.Len(cronJobs.Items, 2)
				for _, cj := range cronJobs.Items {
					s.LessOrEqual(len(cj.Name), k8s.ResourceNameMaxLength)
				}
			} else {
				ds := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: DaemonSetName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace}}
				s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(ds), ds))
			}
		})
	}
}

func (s *DeploymentHandlerSuite) TestReconcile_CreateCronJobs_NodeLabelSelector() {
	s.seedLabeledNodes()
	d := s.createDeploymentHandler()
	s.auditConfig.Spec.Nodes.LabelSelector = &metav1.LabelSelector{
		MatchLabels: map[string]string{"pool": "platform"},
	}
	s.NoError(d.KubeClient.Create(s.ctx, &s.auditConfig))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	cronJobs := &batchv1.CronJobList{}
	listOpts := &client.ListOptions{
		Namespace:     s.auditConfig.Namespace,
		LabelSelector: labels.SelectorFromSet(NodeScanningLabels(s.auditConfig)),
	}
	s.NoError(d.KubeClient.List(s.ctx, cronJobs, listOpts))
	s.Require().Len(cronJobs.Items, 1)
	s.Equal(CronJobName(s.auditConfig.Name, "node01"), cronJobs.Items[0].Name)

	excluded := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: CronJobName(s.auditConfig.Name, "node02"), Namespace: s.auditConfig.Namespace}}
	s.Error(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(excluded), excluded))
}

func (s *DeploymentHandlerSuite) TestReconcile_CreateCronJobs_CustomEnvVars() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	mondooAuditConfig := &s.auditConfig
	mondooAuditConfig.Spec.Nodes.Env = []corev1.EnvVar{{Name: "TEST_ENV", Value: "TEST_VALUE"}}
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	nodes := &corev1.NodeList{}
	s.NoError(d.KubeClient.List(s.ctx, nodes))

	image, err := s.containerImageResolver.CnspecImage(
		s.auditConfig.Spec.Scanner.Image.Name, s.auditConfig.Spec.Scanner.Image.Tag, s.auditConfig.Spec.Scanner.Image.Digest, false)
	s.NoError(err)

	for _, n := range nodes.Items {
		cj := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: CronJobName(s.auditConfig.Name, n.Name), Namespace: s.auditConfig.Namespace}}
		s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(cj), cj))

		cjExpected := CronJob(image, constants.BusyBoxImage, n, &s.auditConfig, false, v1alpha2.MondooOperatorConfig{})
		// Make sure the env vars for both are sorted
		utils.SortEnvVars(cjExpected.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Env)
		utils.SortEnvVars(cj.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Env)
		s.Equal(cjExpected.Spec, cj.Spec)
	}

	// Verify node garbage collection cronjob does not exist (removed in simplification)
	gcCj := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: GarbageCollectCronJobName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace}}
	s.Error(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(gcCj), gcCj))
}

func (s *DeploymentHandlerSuite) TestReconcile_CreateCronJobs_Switch() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	nodes := &corev1.NodeList{}
	s.NoError(d.KubeClient.List(s.ctx, nodes))

	image, err := s.containerImageResolver.CnspecImage(
		s.auditConfig.Spec.Scanner.Image.Name, s.auditConfig.Spec.Scanner.Image.Tag, s.auditConfig.Spec.Scanner.Image.Digest, false)
	s.NoError(err)

	for _, n := range nodes.Items {
		cj := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: CronJobName(s.auditConfig.Name, n.Name), Namespace: s.auditConfig.Namespace}}
		s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(cj), cj))

		cjExpected := CronJob(image, constants.BusyBoxImage, n, &s.auditConfig, false, v1alpha2.MondooOperatorConfig{})
		// Make sure the env vars for both are sorted
		utils.SortEnvVars(cjExpected.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Env)
		utils.SortEnvVars(cj.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Env)
		s.Equal(cjExpected.Spec, cj.Spec)
	}

	mondooAuditConfig.Spec.Nodes.Style = v1alpha2.NodeScanStyle_Deployment // TODO: Change to DaemonSet (no effect on reconcile logic)
	result, err = d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	listOpts := &client.ListOptions{
		Namespace:     s.auditConfig.Namespace,
		LabelSelector: labels.SelectorFromSet(NodeScanningLabels(s.auditConfig)),
	}
	cronjobs := &batchv1.CronJobList{}
	s.NoError(d.KubeClient.List(s.ctx, cronjobs, listOpts))

	s.Empty(cronjobs.Items)

	// Verify node garbage collection cronjob does not exist (removed in simplification)
	gcCj := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: GarbageCollectCronJobName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace}}
	s.Error(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(gcCj), gcCj))
}

func (s *DeploymentHandlerSuite) TestReconcile_UpdateCronJobs() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	nodes := &corev1.NodeList{}
	s.NoError(d.KubeClient.List(s.ctx, nodes))

	image, err := s.containerImageResolver.CnspecImage(
		s.auditConfig.Spec.Scanner.Image.Name, s.auditConfig.Spec.Scanner.Image.Tag, s.auditConfig.Spec.Scanner.Image.Digest, false)
	s.NoError(err)

	// Make sure a cron job exists for one of the nodes
	cj := CronJob(image, constants.BusyBoxImage, nodes.Items[1], &s.auditConfig, false, v1alpha2.MondooOperatorConfig{})
	cj.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Command = []string{"test-command"}
	s.NoError(d.KubeClient.Create(s.ctx, cj))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	for _, n := range nodes.Items {
		cj := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: CronJobName(s.auditConfig.Name, n.Name), Namespace: s.auditConfig.Namespace}}
		s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(cj), cj))

		cjExpected := CronJob(image, constants.BusyBoxImage, n, &s.auditConfig, false, v1alpha2.MondooOperatorConfig{})
		// Make sure the env vars for both are sorted
		utils.SortEnvVars(cjExpected.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Env)
		utils.SortEnvVars(cj.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Env)
		s.Equal(cjExpected.Spec, cj.Spec)
	}
}

func (s *DeploymentHandlerSuite) TestReconcile_CleanCronJobsForNoLongerSelectedNodes() {
	s.seedLabeledNodes()
	d := s.createDeploymentHandler()
	s.NoError(d.KubeClient.Create(s.ctx, &s.auditConfig))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	cronJobs := &batchv1.CronJobList{}
	listOpts := &client.ListOptions{
		Namespace:     s.auditConfig.Namespace,
		LabelSelector: labels.SelectorFromSet(NodeScanningLabels(s.auditConfig)),
	}
	s.NoError(d.KubeClient.List(s.ctx, cronJobs, listOpts))
	s.Require().Len(cronJobs.Items, 2)

	d.Mondoo.Spec.Nodes.LabelSelector = &metav1.LabelSelector{
		MatchLabels: map[string]string{"pool": "platform"},
	}
	result, err = d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	cronJobs = &batchv1.CronJobList{}
	s.NoError(d.KubeClient.List(s.ctx, cronJobs, listOpts))
	s.Require().Len(cronJobs.Items, 1)
	s.Equal(CronJobName(s.auditConfig.Name, "node01"), cronJobs.Items[0].Name)
}

func (s *DeploymentHandlerSuite) TestReconcile_NodeLabelSelectorNoMatchesKeepsConfigAndCleansCronJobs() {
	s.seedLabeledNodes()
	d := s.createDeploymentHandler()
	s.NoError(d.KubeClient.Create(s.ctx, &s.auditConfig))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	cronJobs := &batchv1.CronJobList{}
	listOpts := &client.ListOptions{
		Namespace:     s.auditConfig.Namespace,
		LabelSelector: labels.SelectorFromSet(NodeScanningLabels(s.auditConfig)),
	}
	s.NoError(d.KubeClient.List(s.ctx, cronJobs, listOpts))
	s.Require().Len(cronJobs.Items, 2)

	d.Mondoo.Spec.Nodes.LabelSelector = &metav1.LabelSelector{
		MatchLabels: map[string]string{"pool": "missing"},
	}
	result, err = d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	cronJobs = &batchv1.CronJobList{}
	s.NoError(d.KubeClient.List(s.ctx, cronJobs, listOpts))
	s.Empty(cronJobs.Items)

	cfgMap := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: ConfigMapName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace,
	}}
	s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(cfgMap), cfgMap))
}

func (s *DeploymentHandlerSuite) TestReconcile_CleanCronJobsForDeletedNodes() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	// Reconcile to create the initial cron jobs
	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	nodes := &corev1.NodeList{}
	s.NoError(d.KubeClient.List(s.ctx, nodes))

	// Delete one node
	s.NoError(d.KubeClient.Delete(s.ctx, &nodes.Items[1]))

	// Reconcile again to delete the cron job for the deleted node
	result, err = d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	image, err := s.containerImageResolver.CnspecImage(
		s.auditConfig.Spec.Scanner.Image.Name, s.auditConfig.Spec.Scanner.Image.Tag, s.auditConfig.Spec.Scanner.Image.Digest, false)
	s.NoError(err)

	listOpts := &client.ListOptions{
		Namespace:     s.auditConfig.Namespace,
		LabelSelector: labels.SelectorFromSet(NodeScanningLabels(s.auditConfig)),
	}
	cronJobs := &batchv1.CronJobList{}
	s.NoError(d.KubeClient.List(s.ctx, cronJobs, listOpts))

	s.Equal(1, len(cronJobs.Items))

	cj := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: CronJobName(s.auditConfig.Name, nodes.Items[0].Name), Namespace: s.auditConfig.Namespace}}
	s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(cj), cj))

	cjExpected := CronJob(image, constants.BusyBoxImage, nodes.Items[0], &s.auditConfig, false, v1alpha2.MondooOperatorConfig{})
	// Make sure the env vars for both are sorted
	utils.SortEnvVars(cjExpected.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Env)
	utils.SortEnvVars(cj.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Env)
	s.Equal(cjExpected.Spec, cj.Spec)
}

func (s *DeploymentHandlerSuite) TestReconcile_CreateDaemonSets() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	s.auditConfig.Spec.Nodes.Style = v1alpha2.NodeScanStyle_Deployment // TODO: Change to DaemonSet (no effect on reconcile logic)
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	nodes := &corev1.NodeList{}
	s.NoError(d.KubeClient.List(s.ctx, nodes))

	image, err := s.containerImageResolver.CnspecImage(
		s.auditConfig.Spec.Scanner.Image.Name, s.auditConfig.Spec.Scanner.Image.Tag, s.auditConfig.Spec.Scanner.Image.Digest, false)
	s.NoError(err)

	ds := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: DaemonSetName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace}}
	s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(ds), ds))

	dsExpected := DaemonSet(s.auditConfig, false, image, constants.BusyBoxImage, v1alpha2.MondooOperatorConfig{},
		[]corev1.Toleration{{Key: "node-role.kubernetes.io/master", Value: "true", Effect: corev1.TaintEffectNoExecute}})
	// Make sure the env vars for both are sorted
	utils.SortEnvVars(dsExpected.Spec.Template.Spec.Containers[0].Env)
	utils.SortEnvVars(ds.Spec.Template.Spec.Containers[0].Env)
	s.Equal(dsExpected.Spec, ds.Spec)

	// Verify node garbage collection cronjob does not exist (removed in simplification)
	gcCj := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: GarbageCollectCronJobName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace}}
	s.Error(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(gcCj), gcCj))
}

func (s *DeploymentHandlerSuite) TestReconcile_CreateDaemonSets_NodeLabelSelector() {
	s.seedLabeledNodes()
	d := s.createDeploymentHandler()
	s.auditConfig.Spec.Nodes.Style = v1alpha2.NodeScanStyle_Deployment // TODO: Change to DaemonSet (no effect on reconsile logic)
	s.auditConfig.Spec.Nodes.LabelSelector = &metav1.LabelSelector{
		MatchLabels: map[string]string{"pool": "platform"},
	}
	s.NoError(d.KubeClient.Create(s.ctx, &s.auditConfig))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	ds := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: DaemonSetName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace}}
	s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(ds), ds))
	s.Require().NotNil(ds.Spec.Template.Spec.Affinity)
	s.Require().NotNil(ds.Spec.Template.Spec.Affinity.NodeAffinity)
	nodeSelector := ds.Spec.Template.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution
	s.Require().NotNil(nodeSelector)
	s.Require().Len(nodeSelector.NodeSelectorTerms, 1)
	s.Contains(nodeSelector.NodeSelectorTerms[0].MatchExpressions, corev1.NodeSelectorRequirement{
		Key:      "pool",
		Operator: corev1.NodeSelectorOpIn,
		Values:   []string{"platform"},
	})
}

func (s *DeploymentHandlerSuite) TestReconcile_DaemonSetNodeLabelSelectorCleansLegacyPerNodeResources() {
	s.seedLabeledNodes()
	d := s.createDeploymentHandler()
	s.auditConfig.Spec.Nodes.Style = v1alpha2.NodeScanStyle_Deployment // TODO: Change to DaemonSet (no effect on reconsile logic)
	s.auditConfig.Spec.Nodes.LabelSelector = &metav1.LabelSelector{
		MatchLabels: map[string]string{"pool": "platform"},
	}
	s.NoError(d.KubeClient.Create(s.ctx, &s.auditConfig))

	labels := NodeScanningLabels(s.auditConfig)
	staleDeployment := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{
		Name:      DeploymentName(s.auditConfig.Name, "node02"),
		Namespace: s.auditConfig.Namespace,
		Labels:    labels,
	}}
	staleConfigMap := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name:      ConfigMapNameWithNode(s.auditConfig.Name, "node02"),
		Namespace: s.auditConfig.Namespace,
		Labels:    labels,
	}}
	s.NoError(d.KubeClient.Create(s.ctx, staleDeployment))
	s.NoError(d.KubeClient.Create(s.ctx, staleConfigMap))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	err = d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(staleDeployment), staleDeployment)
	s.True(apierrors.IsNotFound(err))
	err = d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(staleConfigMap), staleConfigMap)
	s.True(apierrors.IsNotFound(err))

	cfgMap := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: ConfigMapName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace,
	}}
	s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(cfgMap), cfgMap))
}

func (s *DeploymentHandlerSuite) TestReconcile_CreateDaemonSets_Switch() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	s.auditConfig.Spec.Nodes.Style = v1alpha2.NodeScanStyle_Deployment // TODO: Change to DaemonSet (no effect on reconcile logic)
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	nodes := &corev1.NodeList{}
	s.NoError(d.KubeClient.List(s.ctx, nodes))

	image, err := s.containerImageResolver.CnspecImage(
		s.auditConfig.Spec.Scanner.Image.Name, s.auditConfig.Spec.Scanner.Image.Tag, s.auditConfig.Spec.Scanner.Image.Digest, false)
	s.NoError(err)

	ds := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: DaemonSetName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace}}
	s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(ds), ds))

	dsExpected := DaemonSet(s.auditConfig, false, image, constants.BusyBoxImage, v1alpha2.MondooOperatorConfig{},
		[]corev1.Toleration{{Key: "node-role.kubernetes.io/master", Value: "true", Effect: corev1.TaintEffectNoExecute}})
	s.Equal(dsExpected.Spec, ds.Spec)

	mondooAuditConfig.Spec.Nodes.Style = v1alpha2.NodeScanStyle_CronJob
	result, err = d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	listOpts := &client.ListOptions{
		Namespace:     s.auditConfig.Namespace,
		LabelSelector: labels.SelectorFromSet(NodeScanningLabels(s.auditConfig)),
	}
	deployments := &appsv1.DeploymentList{}
	s.NoError(d.KubeClient.List(s.ctx, deployments, listOpts))

	s.Empty(deployments.Items)

	// Verify node garbage collection cronjob does not exist (removed in simplification)
	gcCj := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: GarbageCollectCronJobName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace}}
	s.Error(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(gcCj), gcCj))
}

func (s *DeploymentHandlerSuite) TestReconcile_CreateDaemonSets_ScannerSets() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	s.auditConfig.Spec.Nodes.Style = v1alpha2.NodeScanStyle_DaemonSet
	s.auditConfig.Spec.Nodes.ScannerSets = []v1alpha2.NodeScannerSet{
		{
			Name: "control-plane",
			NodeSelector: map[string]string{
				"node-role.kubernetes.io/master": "true",
			},
			Tolerations: []corev1.Toleration{
				{Key: "node-role.kubernetes.io/master", Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoSchedule},
			},
		},
		{
			Name: "workers",
			NodeSelector: map[string]string{
				"node-role.kubernetes.io/worker": "true",
			},
		},
	}
	s.NoError(d.KubeClient.Create(s.ctx, &s.auditConfig))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	controlPlane := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: DaemonSetNameForScannerSet(s.auditConfig.Name, "control-plane"), Namespace: s.auditConfig.Namespace}}
	s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(controlPlane), controlPlane))
	s.Equal("control-plane", controlPlane.Labels["scanner_set"])
	s.Equal(map[string]string{"node-role.kubernetes.io/master": "true"}, controlPlane.Spec.Template.Spec.NodeSelector)
	s.Equal(s.auditConfig.Spec.Nodes.ScannerSets[0].Tolerations, controlPlane.Spec.Template.Spec.Tolerations)

	workers := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: DaemonSetNameForScannerSet(s.auditConfig.Name, "workers"), Namespace: s.auditConfig.Namespace}}
	s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(workers), workers))
	s.Equal("workers", workers.Labels["scanner_set"])
	s.Equal(map[string]string{"node-role.kubernetes.io/worker": "true"}, workers.Spec.Template.Spec.NodeSelector)
	s.Empty(workers.Spec.Template.Spec.Tolerations)

	legacy := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: DaemonSetName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace}}
	s.Error(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(legacy), legacy))
}

func (s *DeploymentHandlerSuite) TestReconcile_NodeScannerSetsRequireDaemonSetStyle() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	s.auditConfig.Spec.Nodes.Style = v1alpha2.NodeScanStyle_CronJob
	s.auditConfig.Spec.Nodes.ScannerSets = []v1alpha2.NodeScannerSet{{Name: "workers"}}
	s.NoError(d.KubeClient.Create(s.ctx, &s.auditConfig))

	_, err := d.Reconcile(s.ctx)
	s.ErrorContains(err, `nodes.scannerSets requires nodes.style "daemonset"`)
	s.Require().Len(d.Mondoo.Status.Conditions, 1)
	s.Equal(v1alpha2.NodeScanningDegraded, d.Mondoo.Status.Conditions[0].Type)
	s.Equal(corev1.ConditionTrue, d.Mondoo.Status.Conditions[0].Status)
	s.Equal("NodeScanningUnavailable", d.Mondoo.Status.Conditions[0].Reason)
}

func (s *DeploymentHandlerSuite) TestReconcile_UpdateDaemonSets() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	s.auditConfig.Spec.Nodes.Style = v1alpha2.NodeScanStyle_Deployment // TODO: Change to DaemonSet (no effect on reconcile logic)
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	nodes := &corev1.NodeList{}
	s.NoError(d.KubeClient.List(s.ctx, nodes))

	image, err := s.containerImageResolver.CnspecImage(
		s.auditConfig.Spec.Scanner.Image.Name, s.auditConfig.Spec.Scanner.Image.Tag, s.auditConfig.Spec.Scanner.Image.Digest, false)
	s.NoError(err)

	// Make sure a daemonset exists
	ds := DaemonSet(s.auditConfig, false, image, constants.BusyBoxImage, v1alpha2.MondooOperatorConfig{}, nil)
	ds.Spec.Template.Spec.Containers[0].Command = []string{"test-command"}
	s.NoError(d.KubeClient.Create(s.ctx, ds))

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	ds = &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: DaemonSetName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace}}
	s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(ds), ds))

	depExpected := DaemonSet(s.auditConfig, false, image, constants.BusyBoxImage, v1alpha2.MondooOperatorConfig{},
		[]corev1.Toleration{{Key: "node-role.kubernetes.io/master", Value: "true", Effect: corev1.TaintEffectNoExecute}})
	s.Equal(depExpected.Spec, ds.Spec)
}

func (s *DeploymentHandlerSuite) TestReconcile_CronJob_NodeScanningStatus() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	// Reconcile to create all resources
	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	// Verify the node scanning status is set to available
	s.Equal(1, len(d.Mondoo.Status.Conditions))
	condition := d.Mondoo.Status.Conditions[0]
	s.Equal("Node Scanning is available", condition.Message)
	s.Equal("NodeScanningAvailable", condition.Reason)
	s.Equal(corev1.ConditionFalse, condition.Status)
	s.Require().Len(d.Mondoo.Status.Scans, 2)
	s.Equal(v1alpha2.MondooAuditConfigScanTypeNodes, d.Mondoo.Status.Scans[0].Type)
	s.Equal("node01", d.Mondoo.Status.Scans[0].Target)
	s.Equal(CronJobName(s.auditConfig.Name, "node01"), d.Mondoo.Status.Scans[0].CronJob)
	s.Equal(v1alpha2.MondooAuditConfigScanPhasePending, d.Mondoo.Status.Scans[0].Phase)
	s.Equal(v1alpha2.MondooAuditConfigScanTypeNodes, d.Mondoo.Status.Scans[1].Type)
	s.Equal("node02", d.Mondoo.Status.Scans[1].Target)
	s.Equal(CronJobName(s.auditConfig.Name, "node02"), d.Mondoo.Status.Scans[1].CronJob)
	s.Equal(v1alpha2.MondooAuditConfigScanPhasePending, d.Mondoo.Status.Scans[1].Phase)

	listOpts := &client.ListOptions{
		Namespace:     s.auditConfig.Namespace,
		LabelSelector: labels.SelectorFromSet(NodeScanningLabels(s.auditConfig)),
	}
	cronJobs := &batchv1.CronJobList{}
	s.NoError(d.KubeClient.List(s.ctx, cronJobs, listOpts))
	node01CronJob := batchv1.CronJob{}
	for _, cronJob := range cronJobs.Items {
		if cronJob.Name == CronJobName(s.auditConfig.Name, "node01") {
			node01CronJob = cronJob
			break
		}
	}
	s.Require().Equal(CronJobName(s.auditConfig.Name, "node01"), node01CronJob.Name)

	now := time.Now().Truncate(time.Second)
	metaNow := metav1.NewTime(now)
	metaHourAgo := metav1.NewTime(now.Add(-1 * time.Hour))
	node01CronJob.Status.LastScheduleTime = &metaNow
	node01CronJob.Status.LastSuccessfulTime = &metaHourAgo

	s.NoError(d.KubeClient.Status().Update(s.ctx, &node01CronJob))

	// Reconcile to update the audit config status
	result, err = d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	// Verify the node scanning status is set to unavailable
	condition = d.Mondoo.Status.Conditions[0]
	s.Equal("Node Scanning is unavailable", condition.Message)
	s.Equal("NodeScanningUnavailable", condition.Reason)
	s.Equal(corev1.ConditionTrue, condition.Status)
	s.Require().Len(d.Mondoo.Status.Scans, 2)
	s.Equal(v1alpha2.MondooAuditConfigScanPhaseFailed, d.Mondoo.Status.Scans[0].Phase)
	s.Equal(&metaNow, d.Mondoo.Status.Scans[0].LastScheduleTime)
	s.Equal(&metaHourAgo, d.Mondoo.Status.Scans[0].LastSuccessfulTime)

	// Make the jobs successful again
	node01CronJob.Status.LastScheduleTime = &metaHourAgo
	node01CronJob.Status.LastSuccessfulTime = &metaNow
	s.NoError(d.KubeClient.Status().Update(s.ctx, &node01CronJob))

	// Reconcile to update the audit config status
	result, err = d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	// Verify the node scanning status is set to available
	condition = d.Mondoo.Status.Conditions[0]
	s.Equal("Node Scanning is available", condition.Message)
	s.Equal("NodeScanningAvailable", condition.Reason)
	s.Equal(corev1.ConditionFalse, condition.Status)
	s.Require().Len(d.Mondoo.Status.Scans, 2)
	s.Equal(v1alpha2.MondooAuditConfigScanPhaseSucceeded, d.Mondoo.Status.Scans[0].Phase)
	s.Equal(&metaHourAgo, d.Mondoo.Status.Scans[0].LastScheduleTime)
	s.Equal(&metaNow, d.Mondoo.Status.Scans[0].LastSuccessfulTime)

	d.Mondoo.Spec.Nodes.Enable = false

	// Reconcile to update the audit config status
	result, err = d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	// Verify the node scanning status is set to disabled
	condition = d.Mondoo.Status.Conditions[0]
	s.Equal("Node Scanning is disabled", condition.Message)
	s.Equal("NodeScanningDisabled", condition.Reason)
	s.Equal(corev1.ConditionFalse, condition.Status)
	s.Require().Len(d.Mondoo.Status.Scans, 1)
	s.Equal(v1alpha2.MondooAuditConfigScanPhaseDisabled, d.Mondoo.Status.Scans[0].Phase)
	s.Equal("all", d.Mondoo.Status.Scans[0].Target)
}

func (s *DeploymentHandlerSuite) TestUpdateDaemonSetScanStatus() {
	tests := []struct {
		name        string
		daemonSet   appsv1.DaemonSet
		wantPhase   v1alpha2.MondooAuditConfigScanPhase
		wantMessage string
	}{
		{
			name: "pending until desired nodes are observed",
			daemonSet: appsv1.DaemonSet{
				Status: appsv1.DaemonSetStatus{
					DesiredNumberScheduled: 0,
					CurrentNumberScheduled: 0,
				},
			},
			wantPhase:   v1alpha2.MondooAuditConfigScanPhasePending,
			wantMessage: "Node scanning DaemonSet has not reported desired nodes yet",
		},
		{
			name: "failed while not scheduled everywhere",
			daemonSet: appsv1.DaemonSet{
				Status: appsv1.DaemonSetStatus{
					DesiredNumberScheduled: 3,
					CurrentNumberScheduled: 2,
				},
			},
			wantPhase:   v1alpha2.MondooAuditConfigScanPhaseFailed,
			wantMessage: "Node scanning DaemonSet is not scheduled on all desired nodes",
		},
		{
			name: "running when scheduled everywhere",
			daemonSet: appsv1.DaemonSet{
				Status: appsv1.DaemonSetStatus{
					DesiredNumberScheduled: 3,
					CurrentNumberScheduled: 3,
				},
			},
			wantPhase:   v1alpha2.MondooAuditConfigScanPhaseRunning,
			wantMessage: "Node scanning DaemonSet is scheduled",
		},
	}

	for _, tt := range tests {
		s.Run(tt.name, func() {
			d := DeploymentHandler{
				Mondoo: &v1alpha2.MondooAuditConfig{},
			}

			d.updateDaemonSetScanStatus([]appsv1.DaemonSet{tt.daemonSet})

			s.Require().Len(d.Mondoo.Status.Scans, 1)
			scan := d.Mondoo.Status.Scans[0]
			s.Equal(v1alpha2.MondooAuditConfigScanTypeNodes, scan.Type)
			s.Equal("all", scan.Target)
			s.Equal(tt.wantPhase, scan.Phase)
			s.Equal(tt.wantMessage, scan.Message)
		})
	}
}

func (s *DeploymentHandlerSuite) TestUpdateDaemonSetScanStatusFailureTakesPrecedenceOverPending() {
	d := DeploymentHandler{Mondoo: &v1alpha2.MondooAuditConfig{}}
	d.updateDaemonSetScanStatus([]appsv1.DaemonSet{
		{Status: appsv1.DaemonSetStatus{}},
		{Status: appsv1.DaemonSetStatus{DesiredNumberScheduled: 2, CurrentNumberScheduled: 1}},
	})
	s.Require().Len(d.Mondoo.Status.Scans, 1)
	s.Equal(v1alpha2.MondooAuditConfigScanPhaseFailed, d.Mondoo.Status.Scans[0].Phase)
}

func (s *DeploymentHandlerSuite) TestReconcile_NodeScanningOOMStatus() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	// Reconcile to create all resources
	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	// Verify the node scanning status is set to available
	s.Equal(1, len(d.Mondoo.Status.Conditions))
	condition := d.Mondoo.Status.Conditions[0]
	s.Equal("Node Scanning is available", condition.Message)
	s.Equal("NodeScanningAvailable", condition.Reason)
	s.Equal(corev1.ConditionFalse, condition.Status)
	s.Len(condition.AffectedPods, 0)

	listOpts := &client.ListOptions{
		Namespace:     s.auditConfig.Namespace,
		LabelSelector: labels.SelectorFromSet(NodeScanningLabels(s.auditConfig)),
	}
	cronJobs := &batchv1.CronJobList{}
	s.NoError(d.KubeClient.List(s.ctx, cronJobs, listOpts))

	oomPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "node-scan-123",
			Namespace: s.auditConfig.Namespace,
			Labels:    NodeScanningLabels(s.auditConfig),
			CreationTimestamp: metav1.Time{
				Time: time.Now(),
			},
		},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{
				{
					Name: "cnspec",
					Resources: corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceMemory: *resource.NewQuantity(1, resource.BinarySI),
						},
					},
				},
			},
		},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{
				{
					Name: "cnspec",
					LastTerminationState: corev1.ContainerState{
						Terminated: &corev1.ContainerStateTerminated{
							ExitCode: 137,
						},
					},
				},
			},
		},
	}

	err = d.KubeClient.Create(s.ctx, oomPod)
	s.NoError(err)

	// Reconcile to update the audit config status
	result, err = d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	pods := &corev1.PodList{}
	s.NoError(d.KubeClient.List(s.ctx, pods, listOpts))
	s.Equal(1, len(pods.Items))

	// Verify the node scanning status is set to unavailable
	condition = d.Mondoo.Status.Conditions[0]
	s.Equal("Node Scanning is unavailable due to OOM", condition.Message)
	s.Len(condition.AffectedPods, 1)
	s.Contains(condition.AffectedPods, "node-scan-123")
	containerMemory := pods.Items[0].Spec.Containers[0].Resources.Limits.Memory()
	s.Equal(containerMemory.String(), condition.MemoryLimit)
	s.Equal("NodeScanningUnavailable", condition.Reason)
	s.Equal(corev1.ConditionTrue, condition.Status)

	err = d.KubeClient.Delete(s.ctx, &pods.Items[0])
	s.NoError(err)
	result, err = d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	// Verify the node scanning status is set to available again
	s.Equal(1, len(d.Mondoo.Status.Conditions))
	condition = d.Mondoo.Status.Conditions[0]
	s.Equal("Node Scanning is available", condition.Message)
	s.Equal("NodeScanningAvailable", condition.Reason)
	s.Equal(corev1.ConditionFalse, condition.Status)
	s.Len(condition.AffectedPods, 0)
}

func (s *DeploymentHandlerSuite) TestReconcile_DisableNodeScanning() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	// Reconcile to create all resources
	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	// Reconcile again to delete the resources
	d.Mondoo.Spec.Nodes.Enable = false
	result, err = d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	configMaps := &corev1.ConfigMapList{}
	s.NoError(d.KubeClient.List(s.ctx, configMaps))
	s.Equal(0, len(configMaps.Items))

	cronJobs := &batchv1.CronJobList{}
	s.NoError(d.KubeClient.List(s.ctx, cronJobs))
	s.Equal(0, len(cronJobs.Items))

	deployments := &appsv1.DeploymentList{}
	s.NoError(d.KubeClient.List(s.ctx, deployments))
	s.Equal(0, len(deployments.Items))
}

func (s *DeploymentHandlerSuite) TestReconcile_CronJob_CustomSchedule() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	customSchedule := "0 0 * * *"
	s.auditConfig.Spec.Nodes.Schedule = customSchedule

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	nodes := &corev1.NodeList{}
	s.NoError(d.KubeClient.List(s.ctx, nodes))

	cj := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: CronJobName(s.auditConfig.Name, nodes.Items[0].Name), Namespace: s.auditConfig.Namespace}}
	s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(cj), cj))

	s.Equal(cj.Spec.Schedule, customSchedule)
}

func (s *DeploymentHandlerSuite) TestReconcile_Deployment_CustomInterval() {
	s.seedNodes()
	d := s.createDeploymentHandler()
	s.auditConfig.Spec.Nodes.Style = v1alpha2.NodeScanStyle_Deployment // TODO: Change to DaemonSet (no effect on reconcile logic)
	mondooAuditConfig := &s.auditConfig
	s.NoError(d.KubeClient.Create(s.ctx, mondooAuditConfig))

	s.auditConfig.Spec.Nodes.IntervalTimer = 1034

	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	nodes := &corev1.NodeList{}
	s.NoError(d.KubeClient.List(s.ctx, nodes))

	ds := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: DaemonSetName(s.auditConfig.Name), Namespace: s.auditConfig.Namespace}}
	s.NoError(d.KubeClient.Get(s.ctx, client.ObjectKeyFromObject(ds), ds))

	command := strings.Join(ds.Spec.Template.Spec.Containers[0].Command, " ")
	s.Contains(command, "--timer")
	s.Contains(command, fmt.Sprintf("%d", s.auditConfig.Spec.Nodes.IntervalTimer))
}

func (s *DeploymentHandlerSuite) TestGarbageCollection_RunsAfterSuccessfulScan() {
	s.seedNodes()
	gcCalled := false
	d := s.createDeploymentHandlerWithGCMock(func(ctx context.Context, req *mondooclient.GarbageCollectAssetsRequest) error {
		gcCalled = true
		s.Contains(req.ManagedBy, "mondoo-operator-")
		s.NotNil(req.DateFilter)
		s.NotEmpty(req.DateFilter.Timestamp)
		s.Equal(mondooclient.Comparison_LESS_THAN, req.DateFilter.Comparison)
		s.Equal(mondooclient.DateFilterField_FILTER_LAST_UPDATED, req.DateFilter.Field)
		return nil
	})
	s.NoError(d.KubeClient.Create(s.ctx, &s.auditConfig))

	// First reconcile - creates resources
	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	// Set lastSuccessfulTime on a CronJob
	cronJobs := &batchv1.CronJobList{}
	listOpts := &client.ListOptions{
		Namespace:     s.auditConfig.Namespace,
		LabelSelector: labels.SelectorFromSet(NodeScanningLabels(s.auditConfig)),
	}
	s.NoError(d.KubeClient.List(s.ctx, cronJobs, listOpts))
	s.Require().NotEmpty(cronJobs.Items)

	now := metav1.Now()
	cronJobs.Items[0].Status.LastSuccessfulTime = &now
	s.NoError(d.KubeClient.Status().Update(s.ctx, &cronJobs.Items[0]))

	// Second reconcile - should trigger GC
	result, err = d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	s.True(gcCalled, "GarbageCollectAssets should have been called")
	s.NotNil(d.Mondoo.Status.LastNodeScanGarbageCollectionTime, "GC timestamp should be set in status")
}

func (s *DeploymentHandlerSuite) TestGarbageCollection_SkipsWhenAlreadyRun() {
	s.seedNodes()
	gcCalled := false
	d := s.createDeploymentHandlerWithGCMock(func(ctx context.Context, opts *mondooclient.GarbageCollectAssetsRequest) error {
		gcCalled = true
		return nil
	})
	s.NoError(d.KubeClient.Create(s.ctx, &s.auditConfig))

	// First reconcile
	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	// Set lastSuccessfulTime on a CronJob
	cronJobs := &batchv1.CronJobList{}
	listOpts := &client.ListOptions{
		Namespace:     s.auditConfig.Namespace,
		LabelSelector: labels.SelectorFromSet(NodeScanningLabels(s.auditConfig)),
	}
	s.NoError(d.KubeClient.List(s.ctx, cronJobs, listOpts))
	s.Require().NotEmpty(cronJobs.Items)

	successTime := metav1.NewTime(time.Now().Add(-1 * time.Hour))
	cronJobs.Items[0].Status.LastSuccessfulTime = &successTime
	s.NoError(d.KubeClient.Status().Update(s.ctx, &cronJobs.Items[0]))

	// Set status to indicate GC was already done at a newer time
	gcTime := metav1.Now()
	d.Mondoo.Status.LastNodeScanGarbageCollectionTime = &gcTime

	// Reconcile - should NOT trigger GC
	result, err = d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	s.False(gcCalled, "GarbageCollectAssets should NOT have been called")
}

func (s *DeploymentHandlerSuite) TestGarbageCollection_FailureStillUpdatesTimestamp() {
	s.seedNodes()
	d := s.createDeploymentHandlerWithGCMock(func(ctx context.Context, opts *mondooclient.GarbageCollectAssetsRequest) error {
		return fmt.Errorf("API error")
	})
	s.NoError(d.KubeClient.Create(s.ctx, &s.auditConfig))

	// First reconcile
	result, err := d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	// Set lastSuccessfulTime on a CronJob
	cronJobs := &batchv1.CronJobList{}
	listOpts := &client.ListOptions{
		Namespace:     s.auditConfig.Namespace,
		LabelSelector: labels.SelectorFromSet(NodeScanningLabels(s.auditConfig)),
	}
	s.NoError(d.KubeClient.List(s.ctx, cronJobs, listOpts))
	s.Require().NotEmpty(cronJobs.Items)

	now := metav1.Now()
	cronJobs.Items[0].Status.LastSuccessfulTime = &now
	s.NoError(d.KubeClient.Status().Update(s.ctx, &cronJobs.Items[0]))

	// Reconcile - GC fails but reconcile should still succeed
	result, err = d.Reconcile(s.ctx)
	s.NoError(err)
	s.True(result.IsZero())

	// Timestamp should still be updated so we don't retry until the next new successful scan
	s.NotNil(d.Mondoo.Status.LastNodeScanGarbageCollectionTime, "GC timestamp should be set even when GC fails")
}

func (s *DeploymentHandlerSuite) createDeploymentHandler() DeploymentHandler {
	return s.createDeploymentHandlerWithClient(s.fakeClientBuilder.Build())
}

func (s *DeploymentHandlerSuite) createDeploymentHandlerWithClient(kubeClient client.Client) DeploymentHandler {
	return DeploymentHandler{
		KubeClient:             kubeClient,
		Mondoo:                 &s.auditConfig,
		ContainerImageResolver: s.containerImageResolver,
		MondooOperatorConfig:   &v1alpha2.MondooOperatorConfig{},
	}
}

// createDeploymentHandlerWithGCMock creates a DeploymentHandler with a mock MondooClientBuilder
// that captures calls to GarbageCollectAssets.
func (s *DeploymentHandlerSuite) createDeploymentHandlerWithGCMock(gcFunc func(context.Context, *mondooclient.GarbageCollectAssetsRequest) error) DeploymentHandler {
	// Create a mock credentials secret so GC can read it
	key := generateTestPrivateKey(s.T())
	mockSA := mondooclient.ServiceAccountCredentials{
		Mrn:         "//agents.api.mondoo.app/spaces/test/serviceaccounts/test",
		ScopeMrn:    "//captain.api.mondoo.app/spaces/test",
		PrivateKey:  key,
		ApiEndpoint: "https://us.api.mondoo.com",
	}
	saData, err := json.Marshal(mockSA) //nolint:gosec
	s.Require().NoError(err)
	credsSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      s.auditConfig.Spec.MondooCredsSecretRef.Name,
			Namespace: s.auditConfig.Namespace,
		},
		Data: map[string][]byte{
			constants.MondooCredsSecretServiceAccountKey: saData,
		},
	}
	s.fakeClientBuilder = s.fakeClientBuilder.WithObjects(credsSecret)

	return DeploymentHandler{
		KubeClient:             s.fakeClientBuilder.Build(),
		Mondoo:                 &s.auditConfig,
		ContainerImageResolver: s.containerImageResolver,
		MondooOperatorConfig:   &v1alpha2.MondooOperatorConfig{},
		MondooClientBuilder: func(opts mondooclient.MondooClientOptions) (mondooclient.MondooClient, error) {
			return &fakeMondooClient{gcFunc: gcFunc}, nil
		},
	}
}

// fakeMondooClient implements just enough of MondooClient to test GC
type fakeMondooClient struct {
	mondooclient.MondooClient
	gcFunc func(context.Context, *mondooclient.GarbageCollectAssetsRequest) error
}

type countingClient struct {
	client.Client
	configMapGets map[string]int
}

func (c *countingClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if _, ok := obj.(*corev1.ConfigMap); ok {
		c.configMapGets[c.configMapKey(key.Namespace, key.Name)]++
	}
	return c.Client.Get(ctx, key, obj, opts...)
}

func (c *countingClient) configMapGetCount(namespace, name string) int {
	return c.configMapGets[c.configMapKey(namespace, name)]
}

func (c *countingClient) configMapKey(namespace, name string) string {
	return namespace + "/" + name
}

func (f *fakeMondooClient) GarbageCollectAssets(ctx context.Context, req *mondooclient.GarbageCollectAssetsRequest) error {
	if f.gcFunc != nil {
		return f.gcFunc(ctx, req)
	}
	return nil
}

// generateTestPrivateKey generates an ECDSA private key and returns its PEM-encoded string.
func generateTestPrivateKey(t *testing.T) string {
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatalf("failed to generate private key: %v", err)
	}
	x509Encoded, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("failed to marshal private key: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: x509Encoded}))
}

func (s *DeploymentHandlerSuite) seedNodes() {
	master := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "node01"},
		Spec: corev1.NodeSpec{
			Taints: []corev1.Taint{
				{Key: "node-role.kubernetes.io/master", Value: "true", Effect: corev1.TaintEffectNoExecute},
			},
		},
	}
	worker := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node02"}}
	s.fakeClientBuilder = s.fakeClientBuilder.WithObjects(master, worker)
}

func (s *DeploymentHandlerSuite) seedLabeledNodes() {
	platform := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "node01",
			Labels: map[string]string{"pool": "platform"},
		},
		Spec: corev1.NodeSpec{
			Taints: []corev1.Taint{
				{Key: "node-role.kubernetes.io/master", Value: "true", Effect: corev1.TaintEffectNoExecute},
			},
		},
	}
	tenant := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "node02",
			Labels: map[string]string{"pool": "tenant"},
		},
	}
	s.fakeClientBuilder = s.fakeClientBuilder.WithObjects(platform, tenant)
}

func (s *DeploymentHandlerSuite) seedKubeSystemNamespace() {
	namespace := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: "kube-system",
			UID:  testClusterUID,
		},
	}
	s.fakeClientBuilder = s.fakeClientBuilder.WithObjects(namespace)
}

func TestDaemonSetDegraded(t *testing.T) {
	tests := []struct {
		name       string
		generation int64
		status     appsv1.DaemonSetStatus
		want       bool
	}{
		{
			name:       "new daemonset not observed yet",
			generation: 1,
			status:     appsv1.DaemonSetStatus{},
		},
		{
			name:       "observed with no desired pods",
			generation: 1,
			status: appsv1.DaemonSetStatus{
				ObservedGeneration:     1,
				DesiredNumberScheduled: 0,
			},
			want: true,
		},
		{
			name:       "ready",
			generation: 1,
			status: appsv1.DaemonSetStatus{
				ObservedGeneration:     1,
				DesiredNumberScheduled: 2,
				NumberReady:            2,
			},
		},
		{
			name:       "scheduled but unavailable",
			generation: 1,
			status: appsv1.DaemonSetStatus{
				ObservedGeneration:     1,
				DesiredNumberScheduled: 2,
				CurrentNumberScheduled: 2,
				NumberUnavailable:      1,
				NumberReady:            1,
			},
			want: true,
		},
		{
			name:       "scheduled but not ready",
			generation: 1,
			status: appsv1.DaemonSetStatus{
				ObservedGeneration:     1,
				DesiredNumberScheduled: 2,
				CurrentNumberScheduled: 2,
				NumberReady:            0,
			},
			want: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, daemonSetDegraded(&appsv1.DaemonSet{
				ObjectMeta: metav1.ObjectMeta{Generation: test.generation},
				Status:     test.status,
			}))
		})
	}
}

func TestDeploymentHandlerSuite(t *testing.T) {
	suite.Run(t, new(DeploymentHandlerSuite))
}
