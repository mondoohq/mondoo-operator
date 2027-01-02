// Copyright Mondoo, Inc. 2026
// SPDX-License-Identifier: BUSL-1.1

package nodes

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/mondoo-operator/api/v1alpha2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestConditions_Disabled(t *testing.T) {
	config := &v1alpha2.MondooAuditConfig{}
	updateNodeConditions(config, true, &corev1.PodList{}, nil)

	cond := config.Status.Conditions[0]
	assert.Equal(t, "Node Scanning is disabled", cond.Message)
	assert.Equal(t, "NodeScanningDisabled", cond.Reason)
	assert.Equal(t, corev1.ConditionFalse, cond.Status)
	assert.Equal(t, v1alpha2.NodeScanningDegraded, cond.Type)
}

func TestConditions_Available(t *testing.T) {
	config := &v1alpha2.MondooAuditConfig{
		Spec: v1alpha2.MondooAuditConfigSpec{
			Nodes: v1alpha2.Nodes{Enable: true},
		},
	}
	updateNodeConditions(config, false, &corev1.PodList{}, nil)

	cond := config.Status.Conditions[0]
	assert.Equal(t, "Node Scanning is available", cond.Message)
	assert.Equal(t, "NodeScanningAvailable", cond.Reason)
	assert.Equal(t, corev1.ConditionFalse, cond.Status)
	assert.Equal(t, v1alpha2.NodeScanningDegraded, cond.Type)
}

func TestConditions_Degraded(t *testing.T) {
	config := &v1alpha2.MondooAuditConfig{
		Spec: v1alpha2.MondooAuditConfigSpec{
			Nodes: v1alpha2.Nodes{Enable: true},
		},
	}
	updateNodeConditions(config, true, &corev1.PodList{}, nil)

	cond := config.Status.Conditions[0]
	assert.Equal(t, "Node Scanning is unavailable", cond.Message)
	assert.Equal(t, "NodeScanningUnavailable", cond.Reason)
	assert.Equal(t, corev1.ConditionTrue, cond.Status)
	assert.Equal(t, v1alpha2.NodeScanningDegraded, cond.Type)
}

func TestConditions_OOM(t *testing.T) {
	config := &v1alpha2.MondooAuditConfig{
		Spec: v1alpha2.MondooAuditConfigSpec{
			Nodes: v1alpha2.Nodes{Enable: true},
		},
	}

	podList := oomPodList()
	pod := podList.Items[0]
	updateNodeConditions(config, true, podList, nil)

	cond := config.Status.Conditions[0]
	assert.Equal(t, oomMessage, cond.Message)
	assert.Equal(t, "NodeScanningUnavailable", cond.Reason)
	assert.Equal(t, corev1.ConditionTrue, cond.Status)
	assert.Equal(t, v1alpha2.NodeScanningDegraded, cond.Type)
	assert.Equal(t, pod.Spec.Containers[0].Resources.Limits.Memory().String(), cond.MemoryLimit)
	assert.Equal(t, []string{pod.Name}, cond.AffectedPods)
}

func TestConditions_OOM_MultiplePods(t *testing.T) {
	config := &v1alpha2.MondooAuditConfig{
		Spec: v1alpha2.MondooAuditConfigSpec{
			Nodes: v1alpha2.Nodes{Enable: true},
		},
	}

	podList := oomPodList()
	pod := podList.Items[0]
	podList = &corev1.PodList{
		Items: []corev1.Pod{
			{},
			{},
			{},
			{},
			pod,
		},
	}
	updateNodeConditions(config, true, podList, nil)

	cond := config.Status.Conditions[0]
	assert.Equal(t, oomMessage, cond.Message)
	assert.Equal(t, "NodeScanningUnavailable", cond.Reason)
	assert.Equal(t, corev1.ConditionTrue, cond.Status)
	assert.Equal(t, v1alpha2.NodeScanningDegraded, cond.Type)
	assert.Equal(t, pod.Spec.Containers[0].Resources.Limits.Memory().String(), cond.MemoryLimit)
	assert.Equal(t, []string{pod.Name}, cond.AffectedPods)
}

func TestConditions_OOM_MultipleNodes(t *testing.T) {
	config := &v1alpha2.MondooAuditConfig{
		Spec: v1alpha2.MondooAuditConfigSpec{
			Nodes: v1alpha2.Nodes{Enable: true},
		},
	}

	podList := oomPodList()
	pod := podList.Items[0]
	podList = &corev1.PodList{
		Items: []corev1.Pod{
			{
				Spec: corev1.PodSpec{
					NodeName: "node2",
				},
			},
			pod,
			{
				Spec: corev1.PodSpec{
					NodeName: "node3",
				},
			},
			{
				Spec: corev1.PodSpec{
					NodeName: "node4",
				},
			},
		},
	}
	updateNodeConditions(config, true, podList, nil)

	cond := config.Status.Conditions[0]
	assert.Equal(t, oomMessage, cond.Message)
	assert.Equal(t, "NodeScanningUnavailable", cond.Reason)
	assert.Equal(t, corev1.ConditionTrue, cond.Status)
	assert.Equal(t, v1alpha2.NodeScanningDegraded, cond.Type)
	assert.Equal(t, pod.Spec.Containers[0].Resources.Limits.Memory().String(), cond.MemoryLimit)
	assert.Equal(t, []string{pod.Name}, cond.AffectedPods)
}

func TestConditions_OOM_Unavailable(t *testing.T) {
	config := &v1alpha2.MondooAuditConfig{
		Spec: v1alpha2.MondooAuditConfigSpec{
			Nodes: v1alpha2.Nodes{Enable: true},
		},
	}

	podList := oomPodList()
	pod := podList.Items[0]
	updateNodeConditions(config, true, podList, nil)

	cond := config.Status.Conditions[0]
	assert.Equal(t, oomMessage, cond.Message)
	assert.Equal(t, "NodeScanningUnavailable", cond.Reason)
	assert.Equal(t, corev1.ConditionTrue, cond.Status)
	assert.Equal(t, v1alpha2.NodeScanningDegraded, cond.Type)
	assert.Equal(t, pod.Spec.Containers[0].Resources.Limits.Memory().String(), cond.MemoryLimit)
	assert.Equal(t, []string{pod.Name}, cond.AffectedPods)

	updateNodeConditions(config, true, &corev1.PodList{}, nil)

	// Verify nothing changed
	cond = config.Status.Conditions[0]
	assert.Equal(t, oomMessage, cond.Message)
	assert.Equal(t, "NodeScanningUnavailable", cond.Reason)
	assert.Equal(t, corev1.ConditionTrue, cond.Status)
	assert.Equal(t, v1alpha2.NodeScanningDegraded, cond.Type)
	assert.Equal(t, pod.Spec.Containers[0].Resources.Limits.Memory().String(), cond.MemoryLimit)
	assert.Equal(t, []string{pod.Name}, cond.AffectedPods)
}

func TestConditions_OOM_Available(t *testing.T) {
	config := &v1alpha2.MondooAuditConfig{
		Spec: v1alpha2.MondooAuditConfigSpec{
			Nodes: v1alpha2.Nodes{Enable: true},
		},
	}
	updateNodeConditions(config, true, oomPodList(), nil)

	cond := config.Status.Conditions[0]
	assert.Equal(t, oomMessage, cond.Message)
	assert.Equal(t, "NodeScanningUnavailable", cond.Reason)
	assert.Equal(t, corev1.ConditionTrue, cond.Status)
	assert.Equal(t, v1alpha2.NodeScanningDegraded, cond.Type)

	updateNodeConditions(config, false, &corev1.PodList{}, nil)

	cond = config.Status.Conditions[0]
	assert.Equal(t, "Node Scanning is available", cond.Message)
	assert.Equal(t, "NodeScanningAvailable", cond.Reason)
	assert.Equal(t, corev1.ConditionFalse, cond.Status)
	assert.Equal(t, v1alpha2.NodeScanningDegraded, cond.Type)
	assert.Empty(t, cond.AffectedPods)
}

func TestConditions_ActiveDeadline(t *testing.T) {
	config := &v1alpha2.MondooAuditConfig{
		Spec: v1alpha2.MondooAuditConfigSpec{
			Nodes: v1alpha2.Nodes{Enable: true},
		},
	}
	updateNodeConditions(config, true, &corev1.PodList{}, []string{"node01"})

	cond := config.Status.Conditions[0]
	assert.Equal(t, "NodeScanningUnavailable", cond.Reason)
	assert.Equal(t, corev1.ConditionTrue, cond.Status)
	assert.Equal(t, v1alpha2.NodeScanningDegraded, cond.Type)
	assert.Contains(t, cond.Message, "activeDeadline")
	assert.Contains(t, cond.Message, "node01")
}

func TestJobExceededActiveDeadline(t *testing.T) {
	tests := []struct {
		name       string
		conditions []batchv1.JobCondition
		want       bool
	}{
		{
			name: "failed because of the deadline",
			conditions: []batchv1.JobCondition{{
				Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: "DeadlineExceeded",
			}},
			want: true,
		},
		{
			name: "failed for another reason",
			conditions: []batchv1.JobCondition{{
				Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: "BackoffLimitExceeded",
			}},
		},
		{
			name: "failed condition not true",
			conditions: []batchv1.JobCondition{{
				Type: batchv1.JobFailed, Status: corev1.ConditionFalse, Reason: "DeadlineExceeded",
			}},
		},
		{
			name: "succeeded",
			conditions: []batchv1.JobCondition{{
				Type: batchv1.JobComplete, Status: corev1.ConditionTrue,
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			job := batchv1.Job{Status: batchv1.JobStatus{Conditions: tt.conditions}}
			assert.Equal(t, tt.want, jobExceededActiveDeadline(job))
		})
	}
}

func oomPodList() *corev1.PodList {
	return &corev1.PodList{
		Items: []corev1.Pod{
			{
				ObjectMeta: metav1.ObjectMeta{CreationTimestamp: metav1.Time{Time: time.Now()}},
				Spec: corev1.PodSpec{
					NodeName: "node1",
					Containers: []corev1.Container{
						{
							Name: "cnspec",
							Resources: corev1.ResourceRequirements{
								Limits: corev1.ResourceList{
									corev1.ResourceMemory: resource.MustParse("1Gi"),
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
			},
		},
	}
}

func TestConditions_RenderInitContainerFailure(t *testing.T) {
	config := &v1alpha2.MondooAuditConfig{
		Spec: v1alpha2.MondooAuditConfigSpec{
			Nodes: v1alpha2.Nodes{Enable: true},
		},
	}
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "node-scan-abc", CreationTimestamp: metav1.Now()},
		Spec:       corev1.PodSpec{NodeName: "node-1"},
		Status: corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{
			Name:  renderNodeInventoryContainerName,
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}},
		}}},
	}

	// A DaemonSet counts the pod as scheduled, so degradedStatus is false here.
	updateNodeConditions(config, false, &corev1.PodList{Items: []corev1.Pod{pod}}, nil)

	cond := config.Status.Conditions[0]
	assert.Equal(t, "Node Scanning is unavailable: init container render-node-inventory failed (ImagePullBackOff)", cond.Message)
	assert.Equal(t, "NodeScanningUnavailable", cond.Reason)
	assert.Equal(t, corev1.ConditionTrue, cond.Status)
	assert.Equal(t, []string{"node-scan-abc"}, cond.AffectedPods)

	// Once the init container starts normally the condition clears.
	pod.Status.InitContainerStatuses[0].State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "PodInitializing"}}
	updateNodeConditions(config, false, &corev1.PodList{Items: []corev1.Pod{pod}}, nil)
	assert.Equal(t, corev1.ConditionFalse, config.Status.Conditions[0].Status)
}

func TestRenderInitFailure(t *testing.T) {
	status := func(name string, state corev1.ContainerState) *corev1.Pod {
		return &corev1.Pod{Status: corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{Name: name, State: state}}}}
	}
	waiting := func(reason string) corev1.ContainerState {
		return corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason}}
	}
	terminated := func(code int32, reason string) corev1.ContainerState {
		return corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: code, Reason: reason}}
	}

	tests := []struct {
		name string
		pod  *corev1.Pod
		want string
	}{
		{"no init container statuses", &corev1.Pod{}, ""},
		{"waiting with a failure reason", status(renderNodeInventoryContainerName, waiting("ImagePullBackOff")), "ImagePullBackOff"},
		{"waiting to initialize", status(renderNodeInventoryContainerName, waiting("PodInitializing")), ""},
		{"creating the container", status(renderNodeInventoryContainerName, waiting("ContainerCreating")), ""},
		{"running", status(renderNodeInventoryContainerName, corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}), ""},
		{"completed", status(renderNodeInventoryContainerName, terminated(0, "Completed")), ""},
		{"terminated with a reason", status(renderNodeInventoryContainerName, terminated(1, "Error")), "Error"},
		{"terminated without a reason", status(renderNodeInventoryContainerName, terminated(2, "")), "exit code 2"},
		{"another init container failing", status("other-init", terminated(1, "Error")), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, renderInitFailure(tt.pod))
		})
	}
}
