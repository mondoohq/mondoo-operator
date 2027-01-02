// Copyright Mondoo, Inc. 2026
// SPDX-License-Identifier: BUSL-1.1

package metrics

import (
	"context"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/metrics"

	"k8s.io/apimachinery/pkg/util/wait"

	"go.mondoo.com/mondoo-operator/api/v1alpha2"
)

var (
	metricsMondooAuditConfigTotal = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name: "mondoo_audit_configs",
			Help: "Number of Mondoo audit configs",
		},
	)

	metricsScanLastSuccessfulTimestampSeconds = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "mondoo_scan_last_successful_timestamp_seconds",
			Help: "Unix timestamp in seconds of the last successful scan. Absent when the scan has no successful run yet.",
		},
		[]string{"namespace", "audit_config", "type", "target"},
	)

	metricsScanLastScheduleTimestampSeconds = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "mondoo_scan_last_schedule_timestamp_seconds",
			Help: "Unix timestamp in seconds of the last schedule of a scan. Absent when the scan has not been scheduled yet.",
		},
		[]string{"namespace", "audit_config", "type", "target"},
	)

	metricsScanPhase = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "mondoo_scan_phase",
			Help: "Current phase of a scan. The value is 1 for the current phase and the series is absent for other phases.",
		},
		[]string{"namespace", "audit_config", "type", "target", "phase"},
	)

	metricsAuditConfigCondition = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "mondoo_audit_config_condition",
			Help: "Current status of a MondooAuditConfig condition. The value is 1 for the current status and the series is absent for other statuses.",
		},
		[]string{"namespace", "audit_config", "condition", "status"},
	)
)

func init() {
	// Register custom metrics with the global prometheus registry
	metrics.Registry.MustRegister(
		metricsMondooAuditConfigTotal,
		metricsScanLastSuccessfulTimestampSeconds,
		metricsScanLastScheduleTimestampSeconds,
		metricsScanPhase,
		metricsAuditConfigCondition,
	)
}

// Add creates a new metrics reconciler and adds it to the Manager.
func Add(mgr manager.Manager) error {
	logger := log.Log.WithName("metrics")
	mr := &MetricsReconciler{
		Client:   mgr.GetClient(),
		Interval: 10 * time.Second,
		log:      logger,
	}
	err := mgr.Add(mr)
	if err != nil {
		logger.Error(err, "failed to add metrics controller to manager")
		return err
	}
	return nil
}

type MetricsReconciler struct {
	Client client.Client

	// Interval is the length of time we sleep between metrics calculations.
	Interval time.Duration

	log logr.Logger
	ctx context.Context
}

// Start begins the metrics loop.
func (mr *MetricsReconciler) Start(ctx context.Context) error {
	mr.log.Info("started metrics controller goroutine")

	mr.ctx = ctx
	// Run forever, sleep at the end:
	wait.Until(mr.metricsLoop, mr.Interval, ctx.Done())

	return nil
}

func (mr *MetricsReconciler) metricsLoop() {
	mondooAuditConfigs := &v1alpha2.MondooAuditConfigList{}
	if err := mr.Client.List(mr.ctx, mondooAuditConfigs); err != nil {
		mr.log.Error(err, "error listing MondooAuditConfigs")
		return
	}
	mr.setMetricMondooAuditConfig(float64(len(mondooAuditConfigs.Items)))
	mr.setScanMetrics(mondooAuditConfigs.Items)
}

func (mr *MetricsReconciler) setMetricMondooAuditConfig(num float64) {
	metricsMondooAuditConfigTotal.Set(num)
}

func (mr *MetricsReconciler) getMetricMondooAuditConfig() float64 {
	m := &dto.Metric{}
	if err := metricsMondooAuditConfigTotal.Write(m); err != nil {
		panic("failed to get metric value")
	}
	return m.Gauge.GetValue()
}

// setScanMetrics replaces the scan and condition metrics with the state of the
// supplied audit configs. Resetting the vectors first removes series for targets
// that no longer exist (removed nodes, external clusters, or audit configs) and
// series for phases or statuses that are no longer current.
func (mr *MetricsReconciler) setScanMetrics(configs []v1alpha2.MondooAuditConfig) {
	metricsScanLastSuccessfulTimestampSeconds.Reset()
	metricsScanLastScheduleTimestampSeconds.Reset()
	metricsScanPhase.Reset()
	metricsAuditConfigCondition.Reset()

	for i := range configs {
		config := &configs[i]
		for _, scan := range config.Status.Scans {
			metricsScanPhase.WithLabelValues(
				config.Namespace, config.Name, string(scan.Type), scan.Target, string(scan.Phase),
			).Set(1)

			if scan.LastScheduleTime != nil {
				metricsScanLastScheduleTimestampSeconds.WithLabelValues(
					config.Namespace, config.Name, string(scan.Type), scan.Target,
				).Set(float64(scan.LastScheduleTime.Unix()))
			}
			if scan.LastSuccessfulTime != nil {
				metricsScanLastSuccessfulTimestampSeconds.WithLabelValues(
					config.Namespace, config.Name, string(scan.Type), scan.Target,
				).Set(float64(scan.LastSuccessfulTime.Unix()))
			}
		}

		for _, condition := range config.Status.Conditions {
			metricsAuditConfigCondition.WithLabelValues(
				config.Namespace, config.Name, string(condition.Type), string(condition.Status),
			).Set(1)
		}
	}
}
