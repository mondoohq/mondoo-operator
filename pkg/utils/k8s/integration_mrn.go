// Copyright Mondoo, Inc. 2026
// SPDX-License-Identifier: BUSL-1.1

package k8s

import (
	"context"
	"encoding/json"
	"fmt"

	"go.mondoo.com/mondoo-operator/api/v1alpha2"
	"go.mondoo.com/mondoo-operator/pkg/client/mondooclient"
	"go.mondoo.com/mondoo-operator/pkg/constants"
	corev1 "k8s.io/api/core/v1"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// TryGetIntegrationMrnForAuditConfig tries to get the integration-mrn for a MondooAuditConfig. If ConsoleIntegration is disabled, no
// integration-mrn is returned but also no error. If the secret does not exist yet, or neither the secret nor the status
// holds an MRN (token exchange has not completed), an empty string is returned without error so the operator can
// continue reconciling.
func TryGetIntegrationMrnForAuditConfig(ctx context.Context, kubeClient client.Client, auditConfig v1alpha2.MondooAuditConfig) (string, error) {
	if !auditConfig.ConsoleIntegrationActive() {
		return "", nil
	}

	secret, err := GetIntegrationSecretForAuditConfig(ctx, kubeClient, auditConfig)
	if err != nil {
		if k8sErrors.IsNotFound(err) {
			return "", nil
		}
		return "", err
	}

	return integrationMrn(auditConfig, *secret), nil
}

// integrationMrn returns the integration MRN from the creds Secret, or the one recorded in
// status if the Secret holds none. The creds Secret may be owned by another tool (Helm,
// GitOps, Terraform, ...) which writes its own content back and thereby drops the key the
// operator added.
func integrationMrn(auditConfig v1alpha2.MondooAuditConfig, secret corev1.Secret) string {
	if mrn := secret.Data[constants.MondooCredsSecretIntegrationMRNKey]; len(mrn) > 0 {
		return string(mrn)
	}
	return auditConfig.Status.IntegrationMRN
}

// GetIntegrationSecretForAuditConfig retrieves the MondooCredsSecretRef for the give MondooAuditConfig.
func GetIntegrationSecretForAuditConfig(ctx context.Context, kubeClient client.Client, auditConfig v1alpha2.MondooAuditConfig) (*corev1.Secret, error) {
	serviceAccountSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      auditConfig.Spec.MondooCredsSecretRef.Name,
			Namespace: auditConfig.Namespace,
		},
	}
	if err := kubeClient.Get(ctx, client.ObjectKeyFromObject(serviceAccountSecret), serviceAccountSecret); err != nil {
		return nil, err
	}

	return serviceAccountSecret, nil
}

// GetIntegrationMrn returns the integration MRN of the MondooAuditConfig, taken from its creds
// Secret or else from its status, and an error if neither holds one.
func GetIntegrationMrn(auditConfig v1alpha2.MondooAuditConfig, secret corev1.Secret) (string, error) {
	mrn := integrationMrn(auditConfig, secret)
	if mrn == "" {
		err := fmt.Errorf("creds Secret %s/%s missing %s key with integration MRN data, and the MondooAuditConfig status holds no integration MRN",
			secret.Namespace, secret.Name, constants.MondooCredsSecretIntegrationMRNKey)
		return "", err
	}
	return mrn, nil
}

func GetServiceAccountFromSecret(secret corev1.Secret) (*mondooclient.ServiceAccountCredentials, error) {
	serviceAccount := &mondooclient.ServiceAccountCredentials{}
	if err := json.Unmarshal(secret.Data[constants.MondooCredsSecretServiceAccountKey], serviceAccount); err != nil {
		msg := "failed to unmarshal creds Secret"
		return nil, fmt.Errorf("%s: %s", msg, err)
	}
	return serviceAccount, nil
}
