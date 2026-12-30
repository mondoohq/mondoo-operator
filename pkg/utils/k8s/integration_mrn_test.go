// Copyright Mondoo, Inc. 2026
// SPDX-License-Identifier: BUSL-1.1

package k8s

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"go.mondoo.com/mondoo-operator/api/v1alpha2"
	"go.mondoo.com/mondoo-operator/pkg/constants"
)

func TestTryGetIntegrationMrnForAuditConfig(t *testing.T) {
	tests := []struct {
		name      string
		enable    bool
		secretMrn string
		statusMrn string
		want      string
	}{
		{name: "integration not active", secretMrn: "from-secret"},
		{name: "from the Secret", enable: true, secretMrn: "from-secret", want: "from-secret"},
		{name: "the Secret wins over the status", secretMrn: "from-secret", statusMrn: "from-status", want: "from-secret"},
		{name: "from the status if the Secret has none", statusMrn: "from-status", want: "from-status"},
		{name: "from the status with enable set", enable: true, statusMrn: "from-status", want: "from-status"},
		{name: "none yet", enable: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "creds", Namespace: "ns"},
				Data:       map[string][]byte{},
			}
			if test.secretMrn != "" {
				secret.Data[constants.MondooCredsSecretIntegrationMRNKey] = []byte(test.secretMrn)
			}
			auditConfig := v1alpha2.MondooAuditConfig{
				ObjectMeta: metav1.ObjectMeta{Name: "config", Namespace: "ns"},
				Spec: v1alpha2.MondooAuditConfigSpec{
					MondooCredsSecretRef: corev1.LocalObjectReference{Name: "creds"},
					ConsoleIntegration:   v1alpha2.ConsoleIntegration{Enable: test.enable},
				},
				Status: v1alpha2.MondooAuditConfigStatus{IntegrationMRN: test.statusMrn},
			}

			mrn, err := TryGetIntegrationMrnForAuditConfig(context.Background(), fake.NewClientBuilder().WithObjects(secret).Build(), auditConfig)

			require.NoError(t, err)
			assert.Equal(t, test.want, mrn)
		})
	}
}
