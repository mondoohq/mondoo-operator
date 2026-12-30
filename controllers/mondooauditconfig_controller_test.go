// Copyright Mondoo, Inc. 2026
// SPDX-License-Identifier: BUSL-1.1

package controllers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	scheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"go.mondoo.com/mondoo-operator/api/v1alpha2"
	"go.mondoo.com/mondoo-operator/controllers/container_image"
	"go.mondoo.com/mondoo-operator/controllers/integration"
	"go.mondoo.com/mondoo-operator/controllers/k8s_scan"
	"go.mondoo.com/mondoo-operator/controllers/nodes"
	"go.mondoo.com/mondoo-operator/controllers/status"
	"go.mondoo.com/mondoo-operator/pkg/client/mondooclient"
	mockmondoo "go.mondoo.com/mondoo-operator/pkg/client/mondooclient/mock"
	"go.mondoo.com/mondoo-operator/pkg/utils/mondoo"
	mondoofake "go.mondoo.com/mondoo-operator/pkg/utils/mondoo/fake"
	"go.mondoo.com/mondoo-operator/pkg/version"
	"go.mondoo.com/mondoo-operator/tests/credentials"
	k8sversion "k8s.io/apimachinery/pkg/version"
)

const (
	testMondooAuditConfigName = "mondoo-config"
	testNamespace             = "mondoo-operator"
	testMondooCredsSecretName = "mondoo-client"
	testMondooTokenSecretName = "mondoo-token'" //nolint:gosec

	testServiceAccountData = `SERVICE ACCOUNT DATA HERE`

	testIntegrationMRN = "//integration.api.mondoo.app/spaces/test-infallible-taussig-123456/integrations/abcdefghhijklmnop"
	testClusterUID     = "d0d0caca-0000-1111-2222-333344445555"
)

var (
	testTokenData            string
	testIntegrationTokenData string

	testMondooServiceAccount = &mondooclient.ServiceAccountCredentials{
		Mrn:         "//agents.api.mondoo.app/spaces/test-infallible-taussig-123456/serviceaccounts/1234567890987654321",
		SpaceMrn:    "//captain.api.mondoo.app/spaces/test-infallible-taussig-123456",
		PrivateKey:  "PRIVATE KEY DATA HERE",
		Certificate: "CERTIFICATE DATA HERE",
		ApiEndpoint: "http://127.0.0.2:8989",
	}
	testMondooServiceAccountDataBytes []byte

	k8sVersion = &k8sversion.Info{GitVersion: "v1.24.0"}
)

func init() {
	utilruntime.Must(v1alpha2.AddToScheme(scheme.Scheme))
	utilruntime.Must(scheme.AddToScheme(scheme.Scheme))
	utilruntime.Must(certmanagerv1.AddToScheme(scheme.Scheme))
}

func TestTokenRegistration(t *testing.T) {
	utilruntime.Must(v1alpha2.AddToScheme(scheme.Scheme))

	testTokenData = credentials.MondooToken(t, "")
	testIntegrationTokenData = credentials.MondooToken(t, testIntegrationMRN)
	testMondooServiceAccount.PrivateKey = credentials.MondooServiceAccount(t)

	var err error
	testMondooServiceAccountDataBytes, err = json.Marshal(testMondooServiceAccount) //nolint:gosec
	require.NoError(t, err, "error converting sample service account data")

	tests := []struct {
		name             string
		existingObjects  []client.Object
		mockMondooClient func(*gomock.Controller) *mockmondoo.MockMondooClient
		verify           func(*testing.T, client.Client)
		expectError      bool
	}{
		{
			name: "generate service account from token secret",
			existingObjects: []client.Object{
				testTokenSecret(),
				testMondooAuditConfig(),
			},
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)

				mClient.EXPECT().ExchangeRegistrationToken(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.ExchangeRegistrationTokenOutput{
					ServiceAccount: testServiceAccountData,
				}, nil)

				return mClient
			},
			verify: func(t *testing.T, kubeClient client.Client) {
				credsSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testMondooCredsSecretName,
						Namespace: testNamespace,
					},
				}
				err := kubeClient.Get(context.TODO(), client.ObjectKeyFromObject(credsSecret), credsSecret)

				assert.NoError(t, err, "error getting secret that should exist")

				// Check StringData because we're using the fake client
				assert.Equal(t, testServiceAccountData, credsSecret.StringData["config"])
			},
		},
		{
			name: "no token, no service account",
			existingObjects: []client.Object{
				testMondooAuditConfig(),
			},
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)

				return mClient
			},
			verify: func(t *testing.T, kubeClient client.Client) {
				credsSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testMondooCredsSecretName,
						Namespace: testNamespace,
					},
				}

				err := kubeClient.Get(context.TODO(), client.ObjectKeyFromObject(credsSecret), credsSecret)
				assert.True(t, errors.IsNotFound(err), "expected Mondoo creds secret to not exist")
			},
		},
		{
			name: "already a Mondoo creds secret",
			existingObjects: func() []client.Object {
				objs := []client.Object{testMondooAuditConfig()}

				objs = append(objs, &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testMondooCredsSecretName,
						Namespace: testNamespace,
					},
					StringData: map[string]string{
						"config": "EXISTING MONDOO CONFIG",
					},
				})

				return objs
			}(),
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)

				return mClient
			},
			verify: func(t *testing.T, kubeClient client.Client) {
				credsSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testMondooCredsSecretName,
						Namespace: testNamespace,
					},
				}
				err := kubeClient.Get(context.TODO(), client.ObjectKeyFromObject(credsSecret), credsSecret)

				assert.NoError(t, err, "unexpected error getting pre-existing Secret")

				assert.Equal(t, "EXISTING MONDOO CONFIG", credsSecret.StringData["config"])
			},
		},
		{
			name: "mondoo API error",
			existingObjects: []client.Object{
				testTokenSecret(),
				testMondooAuditConfig(),
			},
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)

				mClient.EXPECT().ExchangeRegistrationToken(gomock.Any(), gomock.Any()).Times(1).Return(nil, fmt.Errorf("an error occurred"))

				return mClient
			},
			expectError: true,
		},
		{
			name: "malformed JWT",
			existingObjects: func() []client.Object {
				objs := []client.Object{testMondooAuditConfig()}
				sec := testTokenSecret()
				sec.Data["token"] = []byte("NOT JWT DATA")
				objs = append(objs, sec)
				return objs
			}(),
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)

				return mClient
			},
			expectError: true,
		},
		{
			name: "generate service account via Integrations",
			existingObjects: []client.Object{
				testIntegrationTokenSecret(),
				testMondooAuditConfigWithIntegration(),
			},
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)

				mClient.EXPECT().IntegrationRegister(gomock.Any(), &mondooclient.IntegrationRegisterInput{
					Mrn:   testIntegrationMRN,       // verify we are getting the expected integration MRN
					Token: testIntegrationTokenData, // and that the token data matches what was in the token Secret
				}).Times(1).Return(&mondooclient.IntegrationRegisterOutput{
					Mrn:   testIntegrationMRN,
					Creds: testMondooServiceAccount,
				}, nil)

				// expect initial CheckIn() + Configure (always called)
				mClient.EXPECT().IntegrationCheckIn(gomock.Any(), &mondooclient.IntegrationCheckInInput{
					Mrn: testIntegrationMRN,
				}).Times(1).Return(&mondooclient.IntegrationCheckInOutput{ConfigurationMatch: true}, nil)
				mClient.EXPECT().IntegrationConfigure(gomock.Any(), &mondooclient.IntegrationConfigureInput{
					Mrn: testIntegrationMRN,
				}).Times(1).Return(&mondooclient.IntegrationConfigureOutput{
					Details: &mondooclient.IntegrationConfigureDetails{Config: `{}`},
				}, nil)

				mClient.EXPECT().IntegrationReportStatus(gomock.Any(), &mondooclient.ReportStatusRequest{
					Mrn:    testIntegrationMRN,
					Status: mondooclient.Status_ACTIVE,
					Messages: mondooclient.Messages{
						Messages: []mondooclient.IntegrationMessage{
							{
								Message:    "Kubernetes resources scanning is disabled",
								Identifier: status.K8sResourcesScanningIdentifier,
								Status:     mondooclient.MessageStatus_MESSAGE_INFO,
							},
							{
								Message:    "Container image scanning is disabled",
								Identifier: status.ContainerImageScanningIdentifier,
								Status:     mondooclient.MessageStatus_MESSAGE_INFO,
							},
							{
								Message:    "Node scanning is disabled",
								Identifier: status.NodeScanningIdentifier,
								Status:     mondooclient.MessageStatus_MESSAGE_INFO,
							},
							{
								Message:    "No status reported yet",
								Identifier: status.MondooOperatorIdentifier,
								Status:     mondooclient.MessageStatus_MESSAGE_UNKNOWN,
							},
						},
					},
					LastState: status.OperatorCustomState{
						KubernetesVersion: k8sVersion.GitVersion,
						Nodes:             make([]string, 0),
						MondooAuditConfig: status.MondooAuditConfig{Name: testMondooAuditConfigName, Namespace: testNamespace},
						OperatorVersion:   version.Version,
						CnspecVersion:     mondoo.CnspecTag,
					},
				}).Times(1).Return(nil)

				return mClient
			},
			verify: func(t *testing.T, kubeClient client.Client) {
				credsSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testMondooCredsSecretName,
						Namespace: testNamespace,
					},
				}
				err := kubeClient.Get(context.TODO(), client.ObjectKeyFromObject(credsSecret), credsSecret)

				assert.NoError(t, err, "error getting secret that should exist")

				assert.Equal(t, testMondooServiceAccountDataBytes, credsSecret.Data["config"])
			},
		},
		{
			name: "missing owner claim error with autoCreate disabled",
			existingObjects: []client.Object{
				testTokenSecret(),
				func() client.Object {
					mac := testMondooAuditConfigWithIntegration()
					autoCreate := false
					mac.Spec.ConsoleIntegration.AutoCreate = &autoCreate
					return mac
				}(),
			},
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)

				return mClient
			},
			expectError: true,
		},
		{
			name: "auto-create integration from space token",
			existingObjects: []client.Object{
				testTokenSecret(),
				testMondooAuditConfigWithIntegration(),
				testKubeSystemNamespace(),
			},
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)

				// the space token is first exchanged into a provisioner service account
				mClient.EXPECT().ExchangeRegistrationToken(gomock.Any(), &mondooclient.ExchangeRegistrationTokenInput{
					Token: testTokenData,
				}).Times(1).Return(&mondooclient.ExchangeRegistrationTokenOutput{
					ServiceAccount: string(testMondooServiceAccountDataBytes),
				}, nil)

				mClient.EXPECT().IntegrationList(gomock.Any(), &mondooclient.IntegrationListInput{
					ScopeMrn:        testMondooServiceAccount.SpaceMrn,
					Types:           []string{mondooclient.IntegrationTypeK8s},
					ExcludeStatuses: []mondooclient.Status{mondooclient.Status_DELETED},
					Identifiers:     []string{testAuditConfigIdentifier()},
				}).Times(1).Return(&mondooclient.IntegrationListOutput{}, nil)

				mClient.EXPECT().IntegrationCreate(gomock.Any(), &mondooclient.IntegrationCreateInput{
					ScopeMrn: testMondooServiceAccount.SpaceMrn,
					Name:     "mondoo-operator-" + testClusterUID[:8],
					Type:     mondooclient.IntegrationTypeK8s,
					Identifiers: []string{
						testAuditConfigIdentifier(),
						"k8s-cluster-uid:" + testClusterUID,
					},
					LongLivedToken: false,
					Labels:         map[string]string{"mondoo.com/created-by": "mondoo-operator"},
					ConfigurationInput: &mondooclient.IntegrationConfigurationInput{
						K8sOptions: &mondooclient.K8sConfigurationOptionsInput{
							ScanLocalCluster: true,
						},
					},
				}).Times(1).Return(&mondooclient.IntegrationCreateOutput{
					Integration: &mondooclient.Integration{
						Mrn:   testIntegrationMRN,
						Token: testIntegrationTokenData,
					},
				}, nil)

				// registration happens with the integration's own token
				mClient.EXPECT().IntegrationRegister(gomock.Any(), &mondooclient.IntegrationRegisterInput{
					Mrn:   testIntegrationMRN,
					Token: testIntegrationTokenData,
				}).Times(1).Return(&mondooclient.IntegrationRegisterOutput{
					Mrn:   testIntegrationMRN,
					Creds: testMondooServiceAccount,
				}, nil)

				expectInitialCheckIn(mClient)
				mClient.EXPECT().IntegrationReportStatus(gomock.Any(), gomock.Any()).Times(1).Return(nil)

				return mClient
			},
			verify: func(t *testing.T, kubeClient client.Client) {
				credsSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testMondooCredsSecretName,
						Namespace: testNamespace,
					},
				}
				err := kubeClient.Get(context.TODO(), client.ObjectKeyFromObject(credsSecret), credsSecret)
				assert.NoError(t, err, "error getting secret that should exist")

				assert.Equal(t, testMondooServiceAccountDataBytes, credsSecret.Data["config"])
				assert.Equal(t, testIntegrationMRN, string(credsSecret.Data["integrationmrn"]))
				assert.Equal(t, "true", string(credsSecret.Data["operator-managed"]))

				provisionerSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testMondooCredsSecretName + "-provisioner",
						Namespace: testNamespace,
					},
				}
				err = kubeClient.Get(context.TODO(), client.ObjectKeyFromObject(provisionerSecret), provisionerSecret)
				assert.NoError(t, err, "error getting provisioner secret that should exist")
				assert.Equal(t, testMondooServiceAccountDataBytes, provisionerSecret.Data["config"])
				assert.Len(t, provisionerSecret.OwnerReferences, 1, "provisioner secret should be owner-referenced")
			},
		},
		{
			name: "auto-create adopts existing integration",
			existingObjects: []client.Object{
				testTokenSecret(),
				testMondooAuditConfigWithIntegration(),
				testKubeSystemNamespace(),
			},
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)

				mClient.EXPECT().ExchangeRegistrationToken(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.ExchangeRegistrationTokenOutput{
					ServiceAccount: string(testMondooServiceAccountDataBytes),
				}, nil)

				mClient.EXPECT().IntegrationList(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationListOutput{
					Integrations: []mondooclient.Integration{
						{Mrn: testIntegrationMRN},
					},
				}, nil)

				mClient.EXPECT().IntegrationGetToken(gomock.Any(), &mondooclient.IntegrationGetTokenInput{
					Mrn:            testIntegrationMRN,
					LongLivedToken: false,
				}).Times(1).Return(&mondooclient.IntegrationGetTokenOutput{
					Token: testIntegrationTokenData,
				}, nil)

				mClient.EXPECT().IntegrationRegister(gomock.Any(), &mondooclient.IntegrationRegisterInput{
					Mrn:   testIntegrationMRN,
					Token: testIntegrationTokenData,
				}).Times(1).Return(&mondooclient.IntegrationRegisterOutput{
					Mrn:   testIntegrationMRN,
					Creds: testMondooServiceAccount,
				}, nil)

				expectInitialCheckIn(mClient)
				mClient.EXPECT().IntegrationReportStatus(gomock.Any(), gomock.Any()).Times(1).Return(nil)

				return mClient
			},
			verify: func(t *testing.T, kubeClient client.Client) {
				credsSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testMondooCredsSecretName,
						Namespace: testNamespace,
					},
				}
				err := kubeClient.Get(context.TODO(), client.ObjectKeyFromObject(credsSecret), credsSecret)
				assert.NoError(t, err, "error getting secret that should exist")
				assert.Equal(t, testIntegrationMRN, string(credsSecret.Data["integrationmrn"]))
				assert.Equal(t, "true", string(credsSecret.Data["operator-managed"]))
			},
		},
		{
			name: "auto-create errors when registration returns no credentials",
			existingObjects: []client.Object{
				testTokenSecret(),
				testMondooAuditConfigWithIntegration(),
				testKubeSystemNamespace(),
			},
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)

				mClient.EXPECT().ExchangeRegistrationToken(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.ExchangeRegistrationTokenOutput{
					ServiceAccount: string(testMondooServiceAccountDataBytes),
				}, nil)

				mClient.EXPECT().IntegrationList(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationListOutput{}, nil)

				mClient.EXPECT().IntegrationCreate(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationCreateOutput{
					Integration: &mondooclient.Integration{
						Mrn:   testIntegrationMRN,
						Token: testIntegrationTokenData,
					},
				}, nil)

				// a response without credentials must not panic and must fail provisioning
				mClient.EXPECT().IntegrationRegister(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationRegisterOutput{
					Mrn: testIntegrationMRN,
				}, nil)

				return mClient
			},
			expectError: true,
		},
		{
			name: "auto-create errors on empty adoption token",
			existingObjects: []client.Object{
				testTokenSecret(),
				testMondooAuditConfigWithIntegration(),
				testKubeSystemNamespace(),
			},
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)

				mClient.EXPECT().ExchangeRegistrationToken(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.ExchangeRegistrationTokenOutput{
					ServiceAccount: string(testMondooServiceAccountDataBytes),
				}, nil)

				mClient.EXPECT().IntegrationList(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationListOutput{
					Integrations: []mondooclient.Integration{
						{Mrn: testIntegrationMRN},
					},
				}, nil)

				// no registration must be attempted with an empty token
				mClient.EXPECT().IntegrationGetToken(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationGetTokenOutput{}, nil)

				return mClient
			},
			expectError: true,
		},
		{
			name: "auto-create errors on duplicate integrations",
			existingObjects: []client.Object{
				testTokenSecret(),
				testMondooAuditConfigWithIntegration(),
				testKubeSystemNamespace(),
			},
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)

				mClient.EXPECT().ExchangeRegistrationToken(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.ExchangeRegistrationTokenOutput{
					ServiceAccount: string(testMondooServiceAccountDataBytes),
				}, nil)

				mClient.EXPECT().IntegrationList(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationListOutput{
					Integrations: []mondooclient.Integration{
						{Mrn: testIntegrationMRN},
						{Mrn: testIntegrationMRN + "-duplicate"},
					},
				}, nil)

				return mClient
			},
			expectError: true,
		},
		{
			name: "auto-create reuses persisted provisioner credential on retry",
			existingObjects: []client.Object{
				testTokenSecret(),
				testMondooAuditConfigWithIntegration(),
				testKubeSystemNamespace(),
				&corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testMondooCredsSecretName + "-provisioner",
						Namespace: testNamespace,
					},
					Data: map[string][]byte{
						"config": testMondooServiceAccountDataBytes,
					},
				},
			},
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)

				// no ExchangeRegistrationToken: the persisted provisioner credential is reused
				mClient.EXPECT().IntegrationList(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationListOutput{}, nil)

				mClient.EXPECT().IntegrationCreate(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationCreateOutput{
					Integration: &mondooclient.Integration{
						Mrn:   testIntegrationMRN,
						Token: testIntegrationTokenData,
					},
				}, nil)

				mClient.EXPECT().IntegrationRegister(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationRegisterOutput{
					Mrn:   testIntegrationMRN,
					Creds: testMondooServiceAccount,
				}, nil)

				expectInitialCheckIn(mClient)
				mClient.EXPECT().IntegrationReportStatus(gomock.Any(), gomock.Any()).Times(1).Return(nil)

				return mClient
			},
			verify: func(t *testing.T, kubeClient client.Client) {
				credsSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testMondooCredsSecretName,
						Namespace: testNamespace,
					},
				}
				err := kubeClient.Get(context.TODO(), client.ObjectKeyFromObject(credsSecret), credsSecret)
				assert.NoError(t, err, "error getting secret that should exist")
				assert.Equal(t, testIntegrationMRN, string(credsSecret.Data["integrationmrn"]))
			},
		},
		{
			name: "auto-create with service account credential",
			existingObjects: func() []client.Object {
				sec := testTokenSecret()
				sec.Data["token"] = testMondooServiceAccountDataBytes
				return []client.Object{
					sec,
					testMondooAuditConfigWithIntegration(),
					testKubeSystemNamespace(),
				}
			}(),
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)

				// no token exchange: the service account is the provisioner credential
				mClient.EXPECT().IntegrationList(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationListOutput{}, nil)

				mClient.EXPECT().IntegrationCreate(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationCreateOutput{
					Integration: &mondooclient.Integration{
						Mrn:   testIntegrationMRN,
						Token: testIntegrationTokenData,
					},
				}, nil)

				mClient.EXPECT().IntegrationRegister(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationRegisterOutput{
					Mrn:   testIntegrationMRN,
					Creds: testMondooServiceAccount,
				}, nil)

				expectInitialCheckIn(mClient)
				mClient.EXPECT().IntegrationReportStatus(gomock.Any(), gomock.Any()).Times(1).Return(nil)

				return mClient
			},
			verify: func(t *testing.T, kubeClient client.Client) {
				credsSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testMondooCredsSecretName,
						Namespace: testNamespace,
					},
				}
				err := kubeClient.Get(context.TODO(), client.ObjectKeyFromObject(credsSecret), credsSecret)
				assert.NoError(t, err, "error getting secret that should exist")
				assert.Equal(t, testIntegrationMRN, string(credsSecret.Data["integrationmrn"]))
			},
		},
		{
			name: "auto-create from existing creds secret without enable",
			existingObjects: func() []client.Object {
				mac := testMondooAuditConfig()
				mac.Spec.ConsoleIntegration.AutoCreate = boolPtr(true)
				return []client.Object{
					mac,
					&corev1.Secret{
						ObjectMeta: metav1.ObjectMeta{
							Name:      testMondooCredsSecretName,
							Namespace: testNamespace,
						},
						Data: map[string][]byte{
							"config": testMondooServiceAccountDataBytes,
						},
					},
					testKubeSystemNamespace(),
				}
			}(),
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)

				mClient.EXPECT().IntegrationList(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationListOutput{}, nil)

				mClient.EXPECT().IntegrationCreate(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationCreateOutput{
					Integration: &mondooclient.Integration{
						Mrn:   testIntegrationMRN,
						Token: testIntegrationTokenData,
					},
				}, nil)

				mClient.EXPECT().IntegrationRegister(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationRegisterOutput{
					Mrn:   testIntegrationMRN,
					Creds: testMondooServiceAccount,
				}, nil)

				expectInitialCheckIn(mClient)
				mClient.EXPECT().IntegrationReportStatus(gomock.Any(), gomock.Any()).Times(1).Return(nil)

				return mClient
			},
			verify: func(t *testing.T, kubeClient client.Client) {
				credsSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testMondooCredsSecretName,
						Namespace: testNamespace,
					},
				}
				err := kubeClient.Get(context.TODO(), client.ObjectKeyFromObject(credsSecret), credsSecret)
				assert.NoError(t, err, "error getting creds secret")
				assert.Equal(t, testIntegrationMRN, string(credsSecret.Data["integrationmrn"]))
				assert.Equal(t, "true", string(credsSecret.Data["operator-managed"]))

				mac := &v1alpha2.MondooAuditConfig{}
				err = kubeClient.Get(context.TODO(), types.NamespacedName{Name: testMondooAuditConfigName, Namespace: testNamespace}, mac)
				assert.NoError(t, err, "error getting MondooAuditConfig")
				assert.False(t, mac.Spec.ConsoleIntegration.Enable, "spec.enable should remain false")
				assert.Equal(t, testIntegrationMRN, mac.Status.IntegrationMRN, "status.integrationMRN should be set after auto-create")
			},
		},
		{
			name: "auto-create records MRN in status when creds already have integration MRN",
			existingObjects: func() []client.Object {
				mac := testMondooAuditConfig()
				mac.Spec.ConsoleIntegration.AutoCreate = boolPtr(true)
				return []client.Object{
					mac,
					&corev1.Secret{
						ObjectMeta: metav1.ObjectMeta{
							Name:      testMondooCredsSecretName,
							Namespace: testNamespace,
						},
						Data: map[string][]byte{
							"config":         testMondooServiceAccountDataBytes,
							"integrationmrn": []byte(testIntegrationMRN),
						},
					},
				}
			}(),
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)
				mClient.EXPECT().IntegrationReportStatus(gomock.Any(), gomock.Any()).Times(1).Return(nil)
				return mClient
			},
			verify: func(t *testing.T, kubeClient client.Client) {
				mac := &v1alpha2.MondooAuditConfig{}
				err := kubeClient.Get(context.TODO(), types.NamespacedName{Name: testMondooAuditConfigName, Namespace: testNamespace}, mac)
				assert.NoError(t, err)
				assert.False(t, mac.Spec.ConsoleIntegration.Enable, "spec.enable should remain false")
				assert.Equal(t, testIntegrationMRN, mac.Status.IntegrationMRN, "status.integrationMRN should be set from creds secret")
			},
		},
		{
			name: "auto-create skipped when autoCreate is disabled",
			existingObjects: func() []client.Object {
				mac := testMondooAuditConfig()
				mac.Spec.ConsoleIntegration.AutoCreate = boolPtr(false)
				return []client.Object{
					mac,
					&corev1.Secret{
						ObjectMeta: metav1.ObjectMeta{
							Name:      testMondooCredsSecretName,
							Namespace: testNamespace,
						},
						Data: map[string][]byte{
							"config": testMondooServiceAccountDataBytes,
						},
					},
				}
			}(),
			mockMondooClient: func(mockCtrl *gomock.Controller) *mockmondoo.MockMondooClient {
				mClient := mockmondoo.NewMockMondooClient(mockCtrl)
				return mClient
			},
			verify: func(t *testing.T, kubeClient client.Client) {
				mac := &v1alpha2.MondooAuditConfig{}
				err := kubeClient.Get(context.TODO(), types.NamespacedName{Name: testMondooAuditConfigName, Namespace: testNamespace}, mac)
				assert.NoError(t, err)
				assert.False(t, mac.Spec.ConsoleIntegration.Enable, "enable should remain false when autoCreate is disabled")
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			mockCtrl := gomock.NewController(t)
			defer mockCtrl.Finish()

			mClient := test.mockMondooClient(mockCtrl)

			testMondooClientBuilder := func(mondooclient.MondooClientOptions) (mondooclient.MondooClient, error) {
				return mClient, nil
			}

			fakeClient := fake.NewClientBuilder().
				WithStatusSubresource(test.existingObjects...).
				WithObjects(test.existingObjects...).
				Build()

			reconciler := &MondooAuditConfigReconciler{
				MondooClientBuilder: testMondooClientBuilder,
				Client:              fakeClient,
				StatusReporter:      status.NewStatusReporter(fakeClient, testMondooClientBuilder, k8sVersion, mondoofake.NewNoOpContainerImageResolver()),
			}

			// Act
			_, err := reconciler.Reconcile(context.TODO(), reconcile.Request{
				NamespacedName: types.NamespacedName{
					Name:      testMondooAuditConfigName,
					Namespace: testNamespace,
				},
			})

			// Assert

			if test.expectError {
				assert.Error(t, err, "expected error for test case")
			} else {
				assert.NoError(t, err)

				test.verify(t, fakeClient)
			}
		})
	}
}

// The creds Secret of an auto-created integration is often owned by Helm, a GitOps tool or
// Terraform, which writes its own content back and thereby drops the integration MRN the
// operator stored there. The operator has to keep checking in for that integration.
func TestAutoCreatedIntegrationWithOverwrittenCredsSecret(t *testing.T) {
	utilruntime.Must(v1alpha2.AddToScheme(scheme.Scheme))

	testIntegrationTokenData = credentials.MondooToken(t, testIntegrationMRN)
	testMondooServiceAccount.PrivateKey = credentials.MondooServiceAccount(t)
	ownedCreds, err := json.Marshal(testMondooServiceAccount) //nolint:gosec
	require.NoError(t, err)
	registeredSA := *testMondooServiceAccount
	registeredSA.Mrn += "-registered"

	tests := []struct {
		name string
		// overwriteDuringAutoCreate overwrites the Secret before provisioning has returned
		overwriteDuringAutoCreate bool
		// recreateAuditConfig loses the status, as deleting and re-applying the object does
		recreateAuditConfig bool
	}{
		{name: "overwritten after auto-create"},
		{name: "overwritten and MondooAuditConfig recreated", recreateAuditConfig: true},
		{name: "overwritten while auto-create is still running", overwriteDuringAutoCreate: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			mockCtrl := gomock.NewController(t)
			defer mockCtrl.Finish()
			mClient := mockmondoo.NewMockMondooClient(mockCtrl)
			builder := func(mondooclient.MondooClientOptions) (mondooclient.MondooClient, error) {
				return mClient, nil
			}

			auditConfig := testMondooAuditConfig()
			credsSecret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: testMondooCredsSecretName, Namespace: testNamespace},
				Data:       map[string][]byte{"config": ownedCreds},
			}
			kubeClient := fake.NewClientBuilder().
				WithStatusSubresource(auditConfig).
				WithObjects(auditConfig, credsSecret, testKubeSystemNamespace()).
				Build()
			overwriteCredsSecret := func() {
				secret := &corev1.Secret{}
				require.NoError(t, kubeClient.Get(ctx, client.ObjectKeyFromObject(credsSecret), secret))
				secret.Data = map[string][]byte{"config": ownedCreds}
				require.NoError(t, kubeClient.Update(ctx, secret))
			}

			checkIns := 0
			mClient.EXPECT().IntegrationCheckIn(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
				func(_ context.Context, in *mondooclient.IntegrationCheckInInput) (*mondooclient.IntegrationCheckInOutput, error) {
					assert.Equal(t, testIntegrationMRN, in.Mrn)
					checkIns++
					if checkIns == 1 && test.overwriteDuringAutoCreate {
						overwriteCredsSecret()
					}
					return &mondooclient.IntegrationCheckInOutput{ConfigurationMatch: true}, nil
				})
			mClient.EXPECT().IntegrationConfigure(gomock.Any(), gomock.Any()).AnyTimes().
				Return(&mondooclient.IntegrationConfigureOutput{}, nil)
			reports := 0
			mClient.EXPECT().IntegrationReportStatus(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
				func(_ context.Context, in *mondooclient.ReportStatusRequest) error {
					assert.Equal(t, testIntegrationMRN, in.Mrn)
					reports++
					return nil
				})

			// auto-create: exactly one integration is ever created
			mClient.EXPECT().IntegrationList(gomock.Any(), gomock.Any()).Times(1).
				Return(&mondooclient.IntegrationListOutput{}, nil)
			mClient.EXPECT().IntegrationCreate(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationCreateOutput{
				Integration: &mondooclient.Integration{Mrn: testIntegrationMRN, Token: testIntegrationTokenData},
			}, nil)
			registrations := 1
			if test.recreateAuditConfig {
				// without status the operator looks its integration up and re-attaches to it
				registrations = 2
				mClient.EXPECT().IntegrationList(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.IntegrationListOutput{
					Integrations: []mondooclient.Integration{{Mrn: testIntegrationMRN}},
				}, nil)
				mClient.EXPECT().IntegrationGetToken(gomock.Any(), gomock.Any()).Times(1).
					Return(&mondooclient.IntegrationGetTokenOutput{Token: testIntegrationTokenData}, nil)
			}
			mClient.EXPECT().IntegrationRegister(gomock.Any(), gomock.Any()).Times(registrations).
				Return(&mondooclient.IntegrationRegisterOutput{Mrn: testIntegrationMRN, Creds: &registeredSA}, nil)

			reconciler := &MondooAuditConfigReconciler{Client: kubeClient, MondooClientBuilder: builder}
			reconcileOnce := func() {
				_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(auditConfig)})
				require.NoError(t, err)
			}
			restartOperator := func() {
				reconciler.StatusReporter = status.NewStatusReporter(kubeClient, builder, k8sVersion, mondoofake.NewNoOpContainerImageResolver())
			}

			restartOperator()
			reconcileOnce()
			overwriteCredsSecret()

			if test.recreateAuditConfig {
				recreated := &v1alpha2.MondooAuditConfig{}
				require.NoError(t, kubeClient.Get(ctx, client.ObjectKeyFromObject(auditConfig), recreated))
				recreated.Status = v1alpha2.MondooAuditConfigStatus{}
				require.NoError(t, kubeClient.Status().Update(ctx, recreated))
				reconcileOnce()
				overwriteCredsSecret()
			}

			// e.g. the operator was updated on a cluster that is already in this state
			restartOperator()
			reports, checkIns = 0, 0
			reconcileOnce()
			reconcileOnce()
			assert.NotZero(t, reports, "the status is still reported")

			// one pass of the check-in loop
			loopCtx, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			require.NoError(t, (&integration.IntegrationReconciler{
				Client:              kubeClient,
				MondooClientBuilder: builder,
				Interval:            time.Hour,
			}).Start(loopCtx))
			assert.Equal(t, 1, checkIns, "the integration is still checked in")

			updated := &v1alpha2.MondooAuditConfig{}
			require.NoError(t, kubeClient.Get(ctx, client.ObjectKeyFromObject(auditConfig), updated))
			assert.Equal(t, testIntegrationMRN, updated.Status.IntegrationMRN)
			degraded := mondoo.FindMondooAuditConditions(updated.Status.Conditions, v1alpha2.MondooIntegrationDegraded)
			require.NotNil(t, degraded)
			assert.Equal(t, corev1.ConditionFalse, degraded.Status, degraded.Message)

			secret := &corev1.Secret{}
			require.NoError(t, kubeClient.Get(ctx, client.ObjectKeyFromObject(credsSecret), secret))
			assert.Equal(t, map[string][]byte{"config": ownedCreds}, secret.Data, "the operator does not fight the owner of the Secret")
		})
	}
}

func TestReconcileDeletionCleansUpIntegration(t *testing.T) {
	utilruntime.Must(v1alpha2.AddToScheme(scheme.Scheme))

	testMondooServiceAccount.PrivateKey = credentials.MondooServiceAccount(t)
	var err error
	testMondooServiceAccountDataBytes, err = json.Marshal(testMondooServiceAccount) //nolint:gosec
	require.NoError(t, err, "error converting sample service account data")

	mockCtrl := gomock.NewController(t)
	defer mockCtrl.Finish()

	mClient := mockmondoo.NewMockMondooClient(mockCtrl)
	// exactly one DELETED report from the cleanup; the status reporter must stay silent for
	// a MondooAuditConfig that is being deleted
	mClient.EXPECT().IntegrationReportStatus(gomock.Any(), &mondooclient.ReportStatusRequest{
		Mrn:    testIntegrationMRN,
		Status: mondooclient.Status_DELETED,
	}).Times(1).Return(nil)
	mClient.EXPECT().IntegrationDelete(gomock.Any(), &mondooclient.IntegrationDeleteInput{
		Mrn: testIntegrationMRN,
	}).Times(1).Return(nil)

	testMondooClientBuilder := func(mondooclient.MondooClientOptions) (mondooclient.MondooClient, error) {
		return mClient, nil
	}

	mondooAuditConfig := testMondooAuditConfigWithIntegration()
	credsSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testMondooCredsSecretName,
			Namespace: testNamespace,
		},
		Data: map[string][]byte{
			"config":           testMondooServiceAccountDataBytes,
			"integrationmrn":   []byte(testIntegrationMRN),
			"operator-managed": []byte("true"),
		},
	}
	provisionerSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testMondooCredsSecretName + "-provisioner",
			Namespace: testNamespace,
		},
		Data: map[string][]byte{
			"config": testMondooServiceAccountDataBytes,
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithStatusSubresource(mondooAuditConfig).
		WithObjects(mondooAuditConfig, credsSecret, provisionerSecret).
		Build()

	ctx := context.Background()
	// the finalizer keeps the object around with a deletion timestamp
	require.NoError(t, fakeClient.Delete(ctx, mondooAuditConfig))

	reconciler := &MondooAuditConfigReconciler{
		MondooClientBuilder: testMondooClientBuilder,
		Client:              fakeClient,
		StatusReporter:      status.NewStatusReporter(fakeClient, testMondooClientBuilder, k8sVersion, mondoofake.NewNoOpContainerImageResolver()),
	}

	_, err = reconciler.Reconcile(ctx, reconcile.Request{
		NamespacedName: types.NamespacedName{
			Name:      testMondooAuditConfigName,
			Namespace: testNamespace,
		},
	})
	require.NoError(t, err)

	// finalizer removed → object is gone
	err = fakeClient.Get(ctx, client.ObjectKeyFromObject(mondooAuditConfig), mondooAuditConfig)
	assert.True(t, errors.IsNotFound(err), "expected MondooAuditConfig to be deleted after finalizer cleanup")
}

func TestMondooAuditConfigStatus(t *testing.T) {
	utilruntime.Must(v1alpha2.AddToScheme(scheme.Scheme))

	testTokenData = credentials.MondooToken(t, "")
	testIntegrationTokenData = credentials.MondooToken(t, testIntegrationMRN)
	testMondooServiceAccount.PrivateKey = credentials.MondooServiceAccount(t)

	mockCtrl := gomock.NewController(t)
	defer mockCtrl.Finish()

	mClient := mockmondoo.NewMockMondooClient(mockCtrl)
	mClient.EXPECT().ExchangeRegistrationToken(gomock.Any(), gomock.Any()).Times(1).Return(&mondooclient.ExchangeRegistrationTokenOutput{
		ServiceAccount: testServiceAccountData,
	}, nil)

	testMondooClientBuilder := func(mondooclient.MondooClientOptions) (mondooclient.MondooClient, error) {
		return mClient, nil
	}

	mondooAuditConfig := testMondooAuditConfig()
	testToken := testTokenSecret()

	fakeClient := fake.NewClientBuilder().
		WithStatusSubresource(mondooAuditConfig, testToken).
		WithObjects(mondooAuditConfig, testToken).
		Build()

	reconciler := &MondooAuditConfigReconciler{
		MondooClientBuilder: testMondooClientBuilder,
		Client:              fakeClient,
	}

	_, err := reconciler.Reconcile(context.TODO(), reconcile.Request{
		NamespacedName: types.NamespacedName{
			Name:      testMondooAuditConfigName,
			Namespace: testNamespace,
		},
	})
	require.NoError(t, err)

	err = fakeClient.Get(context.TODO(), client.ObjectKeyFromObject(mondooAuditConfig), mondooAuditConfig)
	require.NoError(t, err)

	assert.NotEmptyf(t, mondooAuditConfig.Status, "Status shouldn't be empty")
	assert.NotEmptyf(t, mondooAuditConfig.Status.ReconciledByOperatorVersion, "ReconciledByOperatorVersion shouldn't be empty")
	assert.Equalf(t, mondooAuditConfig.Status.ReconciledByOperatorVersion, version.Version, "expected versions to be equal")
}

func TestMondooAuditConfig_Nodes_Schedule(t *testing.T) {
	utilruntime.Must(v1alpha2.AddToScheme(scheme.Scheme))

	testMondooServiceAccount.PrivateKey = credentials.MondooServiceAccount(t)

	mockCtrl := gomock.NewController(t)
	defer mockCtrl.Finish()

	mClient := mockmondoo.NewMockMondooClient(mockCtrl)
	testMondooClientBuilder := func(mondooclient.MondooClientOptions) (mondooclient.MondooClient, error) {
		return mClient, nil
	}

	mondooAuditConfig := testMondooAuditConfig()
	mondooAuditConfig.Spec.Nodes.Enable = true

	fakeClient := fake.NewClientBuilder().
		WithStatusSubresource(mondooAuditConfig).
		WithObjects(mondooAuditConfig).
		Build()

	ctx := context.Background()
	reconciler := &MondooAuditConfigReconciler{
		MondooClientBuilder: testMondooClientBuilder,
		Client:              fakeClient,
	}

	_, err := reconciler.Reconcile(ctx, reconcile.Request{
		NamespacedName: types.NamespacedName{
			Name:      testMondooAuditConfigName,
			Namespace: testNamespace,
		},
	})
	require.NoError(t, err)

	err = fakeClient.Get(ctx, client.ObjectKeyFromObject(mondooAuditConfig), mondooAuditConfig)
	require.NoError(t, err)

	assert.Equal(t, fmt.Sprintf("%d * * * *", time.Now().Add(1*time.Minute).Minute()), mondooAuditConfig.Spec.Nodes.Schedule)
}

func TestMondooAuditConfig_KubernetesResources_Schedule(t *testing.T) {
	utilruntime.Must(v1alpha2.AddToScheme(scheme.Scheme))

	testMondooServiceAccount.PrivateKey = credentials.MondooServiceAccount(t)

	mockCtrl := gomock.NewController(t)
	defer mockCtrl.Finish()

	mClient := mockmondoo.NewMockMondooClient(mockCtrl)
	testMondooClientBuilder := func(mondooclient.MondooClientOptions) (mondooclient.MondooClient, error) {
		return mClient, nil
	}

	mondooAuditConfig := testMondooAuditConfig()
	mondooAuditConfig.Spec.KubernetesResources.Enable = true

	fakeClient := fake.NewClientBuilder().
		WithStatusSubresource(mondooAuditConfig).
		WithObjects(mondooAuditConfig).
		Build()

	ctx := context.Background()
	reconciler := &MondooAuditConfigReconciler{
		MondooClientBuilder: testMondooClientBuilder,
		Client:              fakeClient,
	}

	_, err := reconciler.Reconcile(ctx, reconcile.Request{
		NamespacedName: types.NamespacedName{
			Name:      testMondooAuditConfigName,
			Namespace: testNamespace,
		},
	})
	require.NoError(t, err)

	err = fakeClient.Get(ctx, client.ObjectKeyFromObject(mondooAuditConfig), mondooAuditConfig)
	require.NoError(t, err)

	assert.Equal(t, fmt.Sprintf("%d * * * *", time.Now().Add(1*time.Minute).Minute()), mondooAuditConfig.Spec.KubernetesResources.Schedule)
}

func TestMondooAuditConfig_Containers_Schedule(t *testing.T) {
	utilruntime.Must(v1alpha2.AddToScheme(scheme.Scheme))

	testMondooServiceAccount.PrivateKey = credentials.MondooServiceAccount(t)

	mockCtrl := gomock.NewController(t)
	defer mockCtrl.Finish()

	mClient := mockmondoo.NewMockMondooClient(mockCtrl)
	testMondooClientBuilder := func(mondooclient.MondooClientOptions) (mondooclient.MondooClient, error) {
		return mClient, nil
	}

	mondooAuditConfig := testMondooAuditConfig()
	mondooAuditConfig.Spec.Containers.Enable = true

	fakeClient := fake.NewClientBuilder().
		WithStatusSubresource(mondooAuditConfig).
		WithObjects(mondooAuditConfig).
		Build()

	ctx := context.Background()
	reconciler := &MondooAuditConfigReconciler{
		MondooClientBuilder: testMondooClientBuilder,
		Client:              fakeClient,
	}

	_, err := reconciler.Reconcile(ctx, reconcile.Request{
		NamespacedName: types.NamespacedName{
			Name:      testMondooAuditConfigName,
			Namespace: testNamespace,
		},
	})
	require.NoError(t, err)

	err = fakeClient.Get(ctx, client.ObjectKeyFromObject(mondooAuditConfig), mondooAuditConfig)
	require.NoError(t, err)

	cronStart := time.Now().Add(1 * time.Minute)
	assert.Equal(t, fmt.Sprintf("%d %d * * *", cronStart.Minute(), cronStart.Hour()), mondooAuditConfig.Spec.Containers.Schedule)
}

func TestMondooAuditConfig_Containers_Enable(t *testing.T) {
	utilruntime.Must(v1alpha2.AddToScheme(scheme.Scheme))

	testMondooServiceAccount.PrivateKey = credentials.MondooServiceAccount(t)

	mockCtrl := gomock.NewController(t)
	defer mockCtrl.Finish()

	mClient := mockmondoo.NewMockMondooClient(mockCtrl)
	testMondooClientBuilder := func(mondooclient.MondooClientOptions) (mondooclient.MondooClient, error) {
		return mClient, nil
	}

	mondooAuditConfig := testMondooAuditConfig()
	mondooAuditConfig.Spec.KubernetesResources.ContainerImageScanning = true

	fakeClient := fake.NewClientBuilder().
		WithStatusSubresource(mondooAuditConfig).
		WithObjects(mondooAuditConfig).
		Build()

	ctx := context.Background()
	reconciler := &MondooAuditConfigReconciler{
		MondooClientBuilder: testMondooClientBuilder,
		Client:              fakeClient,
	}

	_, err := reconciler.Reconcile(ctx, reconcile.Request{
		NamespacedName: types.NamespacedName{
			Name:      testMondooAuditConfigName,
			Namespace: testNamespace,
		},
	})
	require.NoError(t, err)

	err = fakeClient.Get(ctx, client.ObjectKeyFromObject(mondooAuditConfig), mondooAuditConfig)
	require.NoError(t, err)

	assert.True(t, mondooAuditConfig.Spec.Containers.Enable)
	cronStart := time.Now().Add(1 * time.Minute)
	assert.Equal(t, fmt.Sprintf("%d %d * * *", cronStart.Minute(), cronStart.Hour()), mondooAuditConfig.Spec.Containers.Schedule)
}

func TestMondooAuditConfigRecordsConditionEventsFromReconcile(t *testing.T) {
	mondooAuditConfig := testMondooAuditConfig()
	mondooAuditConfig.Spec.Annotations = map[string]string{"invalid": ""}

	fakeClient := fake.NewClientBuilder().
		WithStatusSubresource(mondooAuditConfig).
		WithObjects(mondooAuditConfig).
		Build()

	recorder := record.NewFakeRecorder(1)
	reconciler := &MondooAuditConfigReconciler{
		Client:                 fakeClient,
		StatusReporter:         status.NewStatusReporter(fakeClient, nil, k8sVersion, mondoofake.NewNoOpContainerImageResolver()),
		ContainerImageResolver: mondoofake.NewNoOpContainerImageResolver(),
		EventRecorder:          recorder,
	}

	_, err := reconciler.Reconcile(context.Background(), reconcile.Request{
		NamespacedName: types.NamespacedName{
			Name:      testMondooAuditConfigName,
			Namespace: testNamespace,
		},
	})
	require.NoError(t, err)

	assertRecordedEvent(t, recorder, "Warning", "InvalidAnnotations", "Invalid annotations in MondooAuditConfig")
	assertNoRecordedEvent(t, recorder)
}

func TestRecordConditionEvents(t *testing.T) {
	config := testMondooAuditConfig()
	recorder := record.NewFakeRecorder(4)
	reconciler := &MondooAuditConfigReconciler{EventRecorder: recorder}

	oldConditions := []v1alpha2.MondooAuditConfigCondition{
		{
			Type:    v1alpha2.K8sResourcesScanningDegraded,
			Status:  corev1.ConditionFalse,
			Reason:  "KubernetesResourcesScanningAvailable",
			Message: "Kubernetes Resources Scanning is available",
		},
		{
			Type:    v1alpha2.NodeScanningDegraded,
			Status:  corev1.ConditionTrue,
			Reason:  "NodeScanningUnavailable",
			Message: "Node Scanning is unavailable",
		},
	}
	newConditions := []v1alpha2.MondooAuditConfigCondition{
		{
			Type:    v1alpha2.K8sResourcesScanningDegraded,
			Status:  corev1.ConditionTrue,
			Reason:  "KubernetesResourcesScanningUnavailable",
			Message: "Kubernetes Resources Scanning is unavailable",
		},
		{
			Type:    v1alpha2.NodeScanningDegraded,
			Status:  corev1.ConditionFalse,
			Reason:  "NodeScanningAvailable",
			Message: "Node Scanning is available",
		},
	}

	reconciler.recordConditionEvents(config, oldConditions, newConditions)

	assertRecordedEvent(t, recorder, "Warning", "KubernetesResourcesScanningUnavailable", "Kubernetes Resources Scanning is unavailable")
	assertRecordedEvent(t, recorder, "Normal", "NodeScanningAvailable", "Node Scanning is available")
	assertNoRecordedEvent(t, recorder)
}

func TestRecordConditionEventsSkipsInitialHealthyConditions(t *testing.T) {
	config := testMondooAuditConfig()
	recorder := record.NewFakeRecorder(1)
	reconciler := &MondooAuditConfigReconciler{EventRecorder: recorder}

	newConditions := []v1alpha2.MondooAuditConfigCondition{
		{
			Type:    v1alpha2.K8sContainerImageScanningDegraded,
			Status:  corev1.ConditionFalse,
			Reason:  "KubernetesContainerImageScanningAvailable",
			Message: "Kubernetes Container Image Scanning is available",
		},
	}

	reconciler.recordConditionEvents(config, nil, newConditions)

	assertNoRecordedEvent(t, recorder)
}

func TestRecordConditionEventsSkipsUnchangedConditions(t *testing.T) {
	config := testMondooAuditConfig()
	recorder := record.NewFakeRecorder(1)
	reconciler := &MondooAuditConfigReconciler{EventRecorder: recorder}

	conditions := []v1alpha2.MondooAuditConfigCondition{
		{
			Type:    v1alpha2.K8sContainerImageScanningDegraded,
			Status:  corev1.ConditionFalse,
			Reason:  "KubernetesContainerImageScanningAvailable",
			Message: "Kubernetes Container Image Scanning is available",
		},
	}

	reconciler.recordConditionEvents(config, conditions, conditions)

	assertNoRecordedEvent(t, recorder)
}

func assertRecordedEvent(t *testing.T, recorder *record.FakeRecorder, eventType, reason, message string) {
	t.Helper()

	select {
	case event := <-recorder.Events:
		if !strings.Contains(event, eventType) || !strings.Contains(event, reason) || !strings.Contains(event, message) {
			t.Fatalf("expected event to contain %q, %q, and %q, got %q", eventType, reason, message, event)
		}
	case <-time.After(time.Second):
		t.Fatalf("expected event %s/%s", eventType, reason)
	}
}

func assertNoRecordedEvent(t *testing.T, recorder *record.FakeRecorder) {
	t.Helper()

	select {
	case event := <-recorder.Events:
		t.Fatalf("expected no event, got %q", event)
	default:
	}
}

func testMondooAuditConfig() *v1alpha2.MondooAuditConfig {
	return &v1alpha2.MondooAuditConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testMondooAuditConfigName,
			Namespace: testNamespace,
			Finalizers: []string{
				finalizerString,
			},
		},
		Spec: v1alpha2.MondooAuditConfigSpec{
			MondooCredsSecretRef: corev1.LocalObjectReference{
				Name: testMondooCredsSecretName,
			},
			MondooTokenSecretRef: corev1.LocalObjectReference{
				Name: testMondooTokenSecretName,
			},
		},
	}
}

func testMondooAuditConfigWithIntegration() *v1alpha2.MondooAuditConfig {
	mac := testMondooAuditConfig()
	mac.Spec.ConsoleIntegration.Enable = true

	return mac
}

func testKubeSystemNamespace() *corev1.Namespace {
	return &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: "kube-system",
			UID:  types.UID(testClusterUID),
		},
	}
}

func testAuditConfigIdentifier() string {
	return mondoo.AuditConfigIdentifier(testClusterUID, client.ObjectKey{Namespace: testNamespace, Name: testMondooAuditConfigName})
}

// expectInitialCheckIn registers the mock expectations for the one-off CheckIn (plus the
// Configure that an empty configuration hash always triggers) performed right after a
// service account is registered for an integration.
func expectInitialCheckIn(mClient *mockmondoo.MockMondooClient) {
	mClient.EXPECT().IntegrationCheckIn(gomock.Any(), &mondooclient.IntegrationCheckInInput{
		Mrn: testIntegrationMRN,
	}).Times(1).Return(&mondooclient.IntegrationCheckInOutput{ConfigurationMatch: true}, nil)
	mClient.EXPECT().IntegrationConfigure(gomock.Any(), &mondooclient.IntegrationConfigureInput{
		Mrn: testIntegrationMRN,
	}).Times(1).Return(&mondooclient.IntegrationConfigureOutput{
		Details: &mondooclient.IntegrationConfigureDetails{Config: `{}`},
	}, nil)
}

func testTokenSecret() *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testMondooTokenSecretName,
			Namespace: testNamespace,
		},
		Data: map[string][]byte{
			"token": []byte(testTokenData),
		},
	}
}

func testIntegrationTokenSecret() *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testMondooTokenSecretName,
			Namespace: testNamespace,
		},
		Data: map[string][]byte{
			"token": []byte(testIntegrationTokenData),
		},
	}
}

func TestIsCronJobScanPod(t *testing.T) {
	a := v1alpha2.MondooAuditConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "mondoo-client",
			Namespace: "mondoo-operator",
		},
		Spec: v1alpha2.MondooAuditConfigSpec{
			Nodes: v1alpha2.Nodes{
				Enable: true,
			},
			KubernetesResources: v1alpha2.KubernetesResources{
				Enable: true,
			},
			Containers: v1alpha2.Containers{
				Enable: true,
			},
		},
	}

	nodeCronJobLabels := nodes.NodeScanningLabels(a)
	resourceCronJobLabels := k8s_scan.CronJobLabels(a)
	imageCronJobLabels := container_image.CronJobLabels(a)

	tests := []struct {
		name       string
		podLabels  map[string]string
		wantResult bool
	}{
		{
			name: "node scan pod",
			podLabels: map[string]string{
				"app":       "mondoo",
				"scan":      "nodes",
				"mondoo_cr": "mondoo-client",
				"job-name":  nodeCronJobLabels["job-name"],
			},
			wantResult: true,
		},
		{
			name: "k8s resource scan pod",
			podLabels: map[string]string{
				"app":       "mondoo-k8s-scan",
				"scan":      "k8s",
				"mondoo_cr": "mondoo-client",
				"job-name":  resourceCronJobLabels["job-name"],
			},
			wantResult: true,
		},
		{
			name: "container image scan pod",
			podLabels: map[string]string{
				"app":       "mondoo-container-scan",
				"scan":      "k8s",
				"mondoo_cr": "mondoo-client",
				"job-name":  imageCronJobLabels["job-name"],
			},
			wantResult: true,
		},
		{
			name: "mondoo node scan pod missing label",
			podLabels: map[string]string{
				"scan":      "node",
				"mondoo_cr": "mondoo-client",
				"job-name":  imageCronJobLabels["job-name"],
			},
			wantResult: false,
		},
		{
			name: "non-mondoo node scan pod",
			podLabels: map[string]string{
				"app":       "not-mondoo",
				"scan":      "node",
				"mondoo_cr": "mondoo-client",
				"job-name":  imageCronJobLabels["job-name"],
			},
			wantResult: false,
		},
		{
			name: "invalid pod labels",
			podLabels: map[string]string{
				"app":       "mondoo",
				"component": "invalid",
				"job-name":  "invalid",
			},
			wantResult: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotResult := isCronJobScanPod(a, tt.podLabels)
			if gotResult != tt.wantResult {
				t.Errorf("isCronJobScanPod() = %v, want %v", gotResult, tt.wantResult)
			}
		})
	}
}

func boolPtr(b bool) *bool { return &b }

func reconcileScheduleGuardConfig(t *testing.T, mondooAuditConfig *v1alpha2.MondooAuditConfig) (client.Client, *v1alpha2.MondooAuditConfig, *batchv1.CronJob) {
	t.Helper()
	utilruntime.Must(v1alpha2.AddToScheme(scheme.Scheme))

	fakeClient := fake.NewClientBuilder().
		WithStatusSubresource(mondooAuditConfig).
		WithObjects(mondooAuditConfig, testKubeSystemNamespace()).
		Build()

	reconciler := &MondooAuditConfigReconciler{
		Client:                 fakeClient,
		StatusReporter:         status.NewStatusReporter(fakeClient, nil, k8sVersion, mondoofake.NewNoOpContainerImageResolver()),
		ContainerImageResolver: mondoofake.NewNoOpContainerImageResolver(),
	}

	ctx := context.Background()
	_, err := reconciler.Reconcile(ctx, reconcile.Request{
		NamespacedName: types.NamespacedName{Name: testMondooAuditConfigName, Namespace: testNamespace},
	})
	require.NoError(t, err)

	persisted := &v1alpha2.MondooAuditConfig{}
	require.NoError(t, fakeClient.Get(ctx, client.ObjectKeyFromObject(mondooAuditConfig), persisted))

	cronJob := &batchv1.CronJob{}
	require.NoError(t, fakeClient.Get(ctx, types.NamespacedName{
		Name: k8s_scan.CronJobName(mondooAuditConfig.Name), Namespace: testNamespace,
	}, cronJob))

	return fakeClient, persisted, cronJob
}

func TestMondooAuditConfig_ScheduleGuard_ClampsFrequentSchedule(t *testing.T) {
	mondooAuditConfig := testMondooAuditConfig()
	mondooAuditConfig.Spec.KubernetesResources.Enable = true
	mondooAuditConfig.Spec.KubernetesResources.Schedule = "*/5 * * * *"

	_, persisted, cronJob := reconcileScheduleGuardConfig(t, mondooAuditConfig)

	assert.Equal(t, "0 * * * *", cronJob.Spec.Schedule, "the CronJob runs on the guarded schedule")
	assert.Equal(t, "*/5 * * * *", persisted.Spec.KubernetesResources.Schedule, "the stored spec keeps the configured schedule")

	cond := mondoo.FindMondooAuditConditions(persisted.Status.Conditions, v1alpha2.ScanScheduleGuardedCondition)
	require.NotNil(t, cond)
	assert.Equal(t, corev1.ConditionTrue, cond.Status)
	assert.Equal(t, "ScheduleTooFrequent", cond.Reason)
	assert.Contains(t, cond.Message, `spec.kubernetesResources.schedule "*/5 * * * *" -> "0 * * * *"`)
}

func TestMondooAuditConfig_ScheduleGuard_ClearsConditionOnceScheduleIsSane(t *testing.T) {
	mondooAuditConfig := testMondooAuditConfig()
	mondooAuditConfig.Spec.KubernetesResources.Enable = true
	mondooAuditConfig.Spec.KubernetesResources.Schedule = "30 * * * *"
	mondooAuditConfig.Status.Conditions = []v1alpha2.MondooAuditConfigCondition{{
		Type: v1alpha2.ScanScheduleGuardedCondition, Status: corev1.ConditionTrue, Reason: "ScheduleTooFrequent",
	}}

	_, persisted, cronJob := reconcileScheduleGuardConfig(t, mondooAuditConfig)

	assert.Equal(t, "30 * * * *", cronJob.Spec.Schedule)
	cond := mondoo.FindMondooAuditConditions(persisted.Status.Conditions, v1alpha2.ScanScheduleGuardedCondition)
	require.NotNil(t, cond)
	assert.Equal(t, corev1.ConditionFalse, cond.Status)
}

func TestMondooAuditConfig_ScheduleGuard_Disabled(t *testing.T) {
	mondooAuditConfig := testMondooAuditConfig()
	mondooAuditConfig.Spec.ScheduleGuard.Disable = true
	mondooAuditConfig.Spec.KubernetesResources.Enable = true
	mondooAuditConfig.Spec.KubernetesResources.Schedule = "*/5 * * * *"

	_, persisted, cronJob := reconcileScheduleGuardConfig(t, mondooAuditConfig)

	assert.Equal(t, "*/5 * * * *", cronJob.Spec.Schedule, "a disabled guard leaves the schedule alone")
	cond := mondoo.FindMondooAuditConditions(persisted.Status.Conditions, v1alpha2.ScanScheduleGuardedCondition)
	if cond != nil {
		assert.Equal(t, corev1.ConditionFalse, cond.Status)
	}
}
