// Copyright Mondoo, Inc. 2026
// SPDX-License-Identifier: BUSL-1.1

package mondoo

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/go-logr/logr"
	jwt "github.com/golang-jwt/jwt/v4"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"go.mondoo.com/mondoo-operator/api/v1alpha2"
	"go.mondoo.com/mondoo-operator/pkg/client/mondooclient"
	"go.mondoo.com/mondoo-operator/pkg/constants"
	"go.mondoo.com/mondoo-operator/pkg/utils/k8s"
)

type MondooClientBuilder func(mondooclient.MondooClientOptions) (mondooclient.MondooClient, error)

// CreateServiceAccountFromToken will take the provided Mondoo token and exchange it with the Mondoo API
// for a long lived Mondoo ServiceAccount. When console integration is enabled, the token either carries
// the MRN of an existing integration (in its "owner" claim), or — with autoCreate enabled — is a space-
// scoped credential the operator uses to create the integration itself.
func CreateServiceAccountFromToken(ctx context.Context, kubeClient client.Client, mondooClientBuilder MondooClientBuilder, auditConfig *v1alpha2.MondooAuditConfig, serviceAccountSecret types.NamespacedName, tokenSecretData string, httpProxy *string, httpsProxy *string, noProxy *string, log logr.Logger) error {
	withConsoleIntegration := auditConfig.Spec.ConsoleIntegration.Enable

	// A service account JSON (instead of a JWT) in the token Secret is only meaningful for
	// integration auto-create: it acts as the provisioner credential.
	if cred, ok := parseServiceAccountCredential(tokenSecretData); ok {
		if !withConsoleIntegration || !auditConfig.Spec.ConsoleIntegration.AutoCreateIntegration() {
			err := fmt.Errorf("the token Secret contains a service account, which is only supported with " +
				".spec.consoleIntegration.enable=true and autoCreate enabled; " +
				"for plain service account setups store it in the Secret referenced by .spec.mondooCredsSecretRef instead")
			log.Error(err, "unsupported credential in token Secret")
			return err
		}
		_, err := provisionConsoleIntegration(ctx, kubeClient, mondooClientBuilder, auditConfig, cred, serviceAccountSecret, httpProxy, httpsProxy, noProxy, log)
		return err
	}

	jwtString := strings.TrimSpace(tokenSecretData)

	parser := &jwt.Parser{}
	token, _, err := parser.ParseUnverified(jwtString, jwt.MapClaims{})
	if err != nil {
		log.Error(err, "failed to parse token")
		return err
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		err := fmt.Errorf("failed to type assert claims from token")
		log.Error(err, "failed to extract claim")
		return err
	}
	apiEndpoint := claims["api_endpoint"]

	opts := mondooclient.MondooClientOptions{
		ApiEndpoint: fmt.Sprintf("%v", apiEndpoint),
		Token:       jwtString,
		HttpProxy:   httpProxy,
		HttpsProxy:  httpsProxy,
		NoProxy:     noProxy,
	}

	mClient, err := mondooClientBuilder(opts)
	if err != nil {
		return err
	}

	tokenSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      serviceAccountSecret.Name,
			Namespace: serviceAccountSecret.Namespace,
		},
	}
	if withConsoleIntegration {
		// owner is the MRN of the integration when the token was generated for one
		tokenOwner := fmt.Sprintf("%v", claims["owner"])

		if !IsIntegrationMrn(tokenOwner) {
			if !auditConfig.Spec.ConsoleIntegration.AutoCreateIntegration() {
				err := fmt.Errorf("the token is not bound to a console integration (owner claim %q) and "+
					".spec.consoleIntegration.autoCreate is disabled; provide an integration token or enable autoCreate", tokenOwner)
				log.Error(err, "missing data in token Secret")
				return err
			}

			// A provisioner service account persisted by an earlier (partially failed)
			// provisioning attempt is reused instead of exchanging the token again.
			if cred, ok := loadPersistedProvisionerCredential(ctx, kubeClient, serviceAccountSecret); ok {
				_, err := provisionConsoleIntegration(ctx, kubeClient, mondooClientBuilder, auditConfig, cred, serviceAccountSecret, httpProxy, httpsProxy, noProxy, log)
				return err
			}

			// Exchange the token for a provisioner service account. The roles embedded in the
			// token (e.g. deployment-manager) only take effect through this exchange; the raw
			// registration token itself may only call Register.
			resp, err := mClient.ExchangeRegistrationToken(ctx, &mondooclient.ExchangeRegistrationTokenInput{
				Token: jwtString,
			})
			if err != nil {
				log.Error(err, "failed to exchange token for a provisioner service account")
				return err
			}
			cred, ok := parseServiceAccountCredential(resp.ServiceAccount)
			if !ok {
				err := fmt.Errorf("token exchange returned an invalid service account")
				log.Error(err, "failed to parse provisioner service account")
				return err
			}
			_, err = provisionConsoleIntegration(ctx, kubeClient, mondooClientBuilder, auditConfig, cred, serviceAccountSecret, httpProxy, httpsProxy, noProxy, log)
			return err
		}

		// Do an integration-style registration to associate the generated
		// service account with the Mondoo console Integration
		resp, err := mClient.IntegrationRegister(ctx, &mondooclient.IntegrationRegisterInput{
			Mrn:   tokenOwner,
			Token: jwtString,
		})
		if err != nil {
			log.Error(err, "failed to exchange token for a service account")
			return err
		}

		if resp.Creds == nil {
			err := fmt.Errorf("registering with console integration %s returned no credentials", tokenOwner)
			log.Error(err, "invalid IntegrationRegister response")
			return err
		}

		integrationMrn := resp.Mrn
		credsBytes, err := json.Marshal(*resp.Creds) //nolint:gosec
		if err != nil {
			log.Error(err, "failed to marshal service account creds from IntegrationRegister()")
			return err
		}
		tokenSecret.Data = map[string][]byte{
			constants.MondooCredsSecretServiceAccountKey: credsBytes,
			constants.MondooCredsSecretIntegrationMRNKey: []byte(integrationMrn),
		}
		_, err = k8s.CreateIfNotExist(ctx, kubeClient, tokenSecret, tokenSecret)
		if err != nil {
			log.Error(err, "error while trying to save Mondoo service account into secret")
			return err
		}

		// No easy way to retry this one-off CheckIn(). An error on initial CheckIn()
		// means we'll just retry on the regularly scheduled interval via the integration controller
		_ = performInitialCheckIn(ctx, mondooClientBuilder, integrationMrn, *resp.Creds, httpProxy, httpsProxy, noProxy, log)
	} else {
		// Do a vanilla token-for-service-account exchange
		resp, err := mClient.ExchangeRegistrationToken(ctx, &mondooclient.ExchangeRegistrationTokenInput{
			Token: jwtString,
		})
		if err != nil {
			log.Error(err, "failed to exchange token for a service account")
			return err
		}

		// Save the service account
		tokenSecret.StringData = map[string]string{
			constants.MondooCredsSecretServiceAccountKey: resp.ServiceAccount,
		}
		_, err = k8s.CreateIfNotExist(ctx, kubeClient, tokenSecret, tokenSecret)
		if err != nil {
			log.Error(err, "error while trying to save Mondoo service account into secret")
			return err
		}
	}

	log.Info("saved Mondoo service account", "secret", fmt.Sprintf("%s/%s", serviceAccountSecret.Namespace, serviceAccountSecret.Name))

	return nil
}

func performInitialCheckIn(ctx context.Context, mondooClientBuilder MondooClientBuilder, integrationMrn string, sa mondooclient.ServiceAccountCredentials, httpProxy *string, httpsProxy *string, noProxy *string, logger logr.Logger) error {
	if _, err := IntegrationCheckIn(ctx, integrationMrn, "", sa, mondooClientBuilder, httpProxy, httpsProxy, noProxy, logger); err != nil {
		logger.Error(err, "initial CheckIn() failed, will CheckIn() periodically", "integrationMRN", integrationMrn)
		return err
	}
	return nil
}
