// Copyright Mondoo, Inc. 2026
// SPDX-License-Identifier: BUSL-1.1

package metrics

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/go-logr/zapr"
	"github.com/golang/mock/gomock"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/suite"
	"go.mondoo.com/mondoo-operator/api/v1alpha2"
	"go.uber.org/zap"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const (
	testNamespace             = "mondoo-operator"
	testMondooCredsSecretName = "mondoo-client"
)

type MetricsReconcilerSuite struct {
	suite.Suite
	fakeClientBuilder *fake.ClientBuilder
}

var testLogger logr.Logger

func (s *MetricsReconcilerSuite) SetupSuite() {
	utilruntime.Must(clientgoscheme.AddToScheme(clientgoscheme.Scheme))
	utilruntime.Must(v1alpha2.AddToScheme(clientgoscheme.Scheme))

	// Setup logging
	var err error
	cfg := zap.NewDevelopmentConfig()

	cfg.InitialFields = map[string]interface{}{
		"controller": "metrics-test",
	}

	zapLog, err := cfg.Build()
	s.Require().NoError(err, "failed to set up logging for test cases")

	testLogger = zapr.NewLogger(zapLog)
}

func (s *MetricsReconcilerSuite) BeforeTest(suiteName, testName string) {
	s.fakeClientBuilder = fake.NewClientBuilder()
	metricsScanLastSuccessfulTimestampSeconds.Reset()
	metricsScanLastScheduleTimestampSeconds.Reset()
	metricsScanPhase.Reset()
	metricsAuditConfigCondition.Reset()
}

func (s *MetricsReconcilerSuite) TestMetricMondooAuditConfig() {
	mondooAuditConfig := testMondooAuditConfig()

	existingObjects := []runtime.Object{
		mondooAuditConfig,
	}
	fakeClient := fake.NewClientBuilder().WithRuntimeObjects(existingObjects...).Build()
	mockCtrl := gomock.NewController(s.T())
	ctx := context.Background()
	mr := &MetricsReconciler{
		Client: fakeClient,
		ctx:    ctx,
		log:    testLogger,
	}
	mondooAuditConfigs := &v1alpha2.MondooAuditConfigList{}
	if err := mr.Client.List(mr.ctx, mondooAuditConfigs); err != nil {
		mr.log.Error(err, "error listing MondooAuditConfigs")
		return
	}
	mr.setMetricMondooAuditConfig(float64(len(mondooAuditConfigs.Items)))
	count := mr.getMetricMondooAuditConfig()
	s.Assert().Equal(float64(len(mondooAuditConfigs.Items)), count)
	mockCtrl.Finish()
}

func (s *MetricsReconcilerSuite) TestScanMetrics() {
	config := testMondooAuditConfig()
	lastSchedule := metav1.NewTime(time.Unix(1700000000, 0))
	lastSuccess := metav1.NewTime(time.Unix(1700003600, 0))
	config.Status.Scans = []v1alpha2.MondooAuditConfigScanStatus{
		{
			Type:               v1alpha2.MondooAuditConfigScanTypeNodes,
			Target:             "node-a",
			Phase:              v1alpha2.MondooAuditConfigScanPhaseRunning,
			LastScheduleTime:   &lastSchedule,
			LastSuccessfulTime: &lastSuccess,
		},
		{
			Type:   v1alpha2.MondooAuditConfigScanTypeContainerImages,
			Target: "local",
			Phase:  v1alpha2.MondooAuditConfigScanPhasePending,
		},
	}
	config.Status.Conditions = []v1alpha2.MondooAuditConfigCondition{
		{
			Type:   v1alpha2.NodeScanningDegraded,
			Status: corev1.ConditionTrue,
		},
		{
			Type:   v1alpha2.K8sResourcesScanningDegraded,
			Status: corev1.ConditionFalse,
		},
	}

	mr := &MetricsReconciler{
		Client: fake.NewClientBuilder().WithRuntimeObjects(config).Build(),
		ctx:    context.Background(),
		log:    testLogger,
	}
	mr.metricsLoop()

	s.Equal(float64(1), mr.getMetricMondooAuditConfig())
	s.Equal(map[string]float64{
		metricKey(map[string]string{
			"namespace": testNamespace, "audit_config": config.Name,
			"type": "Nodes", "target": "node-a",
		}): 1700003600,
	}, gatherMetricValues(s.T(), metricsScanLastSuccessfulTimestampSeconds))
	s.Equal(map[string]float64{
		metricKey(map[string]string{
			"namespace": testNamespace, "audit_config": config.Name,
			"type": "Nodes", "target": "node-a",
		}): 1700000000,
	}, gatherMetricValues(s.T(), metricsScanLastScheduleTimestampSeconds))
	s.Equal(map[string]float64{
		metricKey(map[string]string{
			"namespace": testNamespace, "audit_config": config.Name,
			"type": "Nodes", "target": "node-a", "phase": "Running",
		}): 1,
		metricKey(map[string]string{
			"namespace": testNamespace, "audit_config": config.Name,
			"type": "ContainerImages", "target": "local", "phase": "Pending",
		}): 1,
	}, gatherMetricValues(s.T(), metricsScanPhase))
	s.Equal(map[string]float64{
		metricKey(map[string]string{
			"namespace": testNamespace, "audit_config": config.Name,
			"condition": "NodeScanningDegraded", "status": "True",
		}): 1,
		metricKey(map[string]string{
			"namespace": testNamespace, "audit_config": config.Name,
			"condition": "K8sResourcesScanningDegraded", "status": "False",
		}): 1,
	}, gatherMetricValues(s.T(), metricsAuditConfigCondition))
}

func (s *MetricsReconcilerSuite) TestScanMetrics_RemovesStaleSeries() {
	config := testMondooAuditConfig()
	config.Status.Scans = []v1alpha2.MondooAuditConfigScanStatus{
		{
			Type:   v1alpha2.MondooAuditConfigScanTypeNodes,
			Target: "node-a",
			Phase:  v1alpha2.MondooAuditConfigScanPhaseRunning,
		},
		{
			Type:   v1alpha2.MondooAuditConfigScanTypeNodes,
			Target: "node-b",
			Phase:  v1alpha2.MondooAuditConfigScanPhaseFailed,
		},
	}
	config.Status.Conditions = []v1alpha2.MondooAuditConfigCondition{
		{Type: v1alpha2.NodeScanningDegraded, Status: corev1.ConditionTrue},
	}

	mr := &MetricsReconciler{
		Client: fake.NewClientBuilder().WithRuntimeObjects(config).Build(),
		ctx:    context.Background(),
		log:    testLogger,
	}
	mr.metricsLoop()
	s.Len(gatherMetricValues(s.T(), metricsScanPhase), 2)

	updated := config.DeepCopy()
	updated.Status.Scans = []v1alpha2.MondooAuditConfigScanStatus{
		{
			Type:   v1alpha2.MondooAuditConfigScanTypeNodes,
			Target: "node-a",
			Phase:  v1alpha2.MondooAuditConfigScanPhaseSucceeded,
		},
	}
	updated.Status.Conditions = []v1alpha2.MondooAuditConfigCondition{
		{Type: v1alpha2.NodeScanningDegraded, Status: corev1.ConditionFalse},
	}
	mr.Client = fake.NewClientBuilder().WithRuntimeObjects(updated).Build()
	mr.metricsLoop()

	s.Equal(map[string]float64{
		metricKey(map[string]string{
			"namespace": testNamespace, "audit_config": config.Name,
			"type": "Nodes", "target": "node-a", "phase": "Succeeded",
		}): 1,
	}, gatherMetricValues(s.T(), metricsScanPhase))
	s.Equal(map[string]float64{
		metricKey(map[string]string{
			"namespace": testNamespace, "audit_config": config.Name,
			"condition": "NodeScanningDegraded", "status": "False",
		}): 1,
	}, gatherMetricValues(s.T(), metricsAuditConfigCondition))

	// Removing the audit config removes all of its scan and condition series.
	mr.Client = fake.NewClientBuilder().Build()
	mr.metricsLoop()
	s.Empty(gatherMetricValues(s.T(), metricsScanLastSuccessfulTimestampSeconds))
	s.Empty(gatherMetricValues(s.T(), metricsScanLastScheduleTimestampSeconds))
	s.Empty(gatherMetricValues(s.T(), metricsScanPhase))
	s.Empty(gatherMetricValues(s.T(), metricsAuditConfigCondition))
}

func TestDeploymentHandlerSuite(t *testing.T) {
	suite.Run(t, new(MetricsReconcilerSuite))
}

func metricKey(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%q", k, labels[k]))
	}
	return strings.Join(parts, ",")
}

func gatherMetricValues(t *testing.T, collector prometheus.Collector) map[string]float64 {
	t.Helper()
	ch := make(chan prometheus.Metric)
	go func() {
		collector.Collect(ch)
		close(ch)
	}()

	values := map[string]float64{}
	for metric := range ch {
		var m dto.Metric
		if err := metric.Write(&m); err != nil {
			t.Fatalf("failed to write metric: %v", err)
		}
		labels := make(map[string]string, len(m.Label))
		for _, label := range m.Label {
			labels[label.GetName()] = label.GetValue()
		}
		values[metricKey(labels)] = m.GetGauge().GetValue()
	}
	return values
}

func testMondooAuditConfig() *v1alpha2.MondooAuditConfig {
	return &v1alpha2.MondooAuditConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-mondoo-config",
			Namespace: testNamespace,
		},
		Spec: v1alpha2.MondooAuditConfigSpec{
			MondooCredsSecretRef: corev1.LocalObjectReference{
				Name: testMondooCredsSecretName,
			},
		},
	}
}
