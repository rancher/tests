package auth

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/rancher/shepherd/clients/rancher"
	"github.com/rancher/shepherd/clients/rancher/auth"
	"github.com/rancher/shepherd/clients/rancher/auth/oidcprovider"
	"github.com/rancher/shepherd/clients/rancher/auth/saml"
	v3 "github.com/rancher/shepherd/clients/rancher/generated/management/v3"
	authext "github.com/rancher/shepherd/extensions/auth"
	"github.com/rancher/shepherd/extensions/defaults"
	"github.com/rancher/shepherd/pkg/session"
	authconfigsapi "github.com/rancher/tests/actions/kubeapi/authconfigs"
	rbacapi "github.com/rancher/tests/actions/kubeapi/rbac"
	"github.com/rancher/tests/actions/rbac"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kwait "k8s.io/apimachinery/pkg/util/wait"
)

const (
	AuthProvCleanupAnnotationKey           = "management.cattle.io/auth-provider-cleanup"
	AuthProvCleanupAnnotationValLocked     = "rancher-locked"
	AuthProvCleanupAnnotationValUnlocked   = "unlocked"
	AuthProvCleanupAnnotationValUserLocked = "user-locked"
	OpenLdapAuthInput                      = "openLdapAuthInput"
	ActiveDirectoryAuthInput               = "activeDirectoryAuthInput"
	AccessModeUnrestricted                 = "unrestricted"
	AccessModeRestricted                   = "restricted"
	AccessModeRequired                     = "required"
	OpenLdap                               = "openldap"
	ActiveDirectory                        = "activedirectory"
	KeycloakSAML                           = "keycloak"
	GenericSAML                            = "genericsaml"
	KeycloakOIDC                           = "keycloakoidc"
	Cognito                                = "cognito"
	OpenLdapPasswordSecretID               = "openldapconfig-serviceaccountpassword"
	ActiveDirectoryPasswordSecretID        = "activedirectoryconfig-serviceaccountpassword"
	KeycloakSAMLKeySecretID                = "keycloakconfig-spkey"
	GenericSAMLKeySecretID                 = "genericsamlconfig-spkey"
	KeycloakOIDCClientSecretID             = "keycloakoidcconfig-clientsecret"
	MultiAuthProvidersFeatureFlag          = "multiple-auth-providers"
	PrincipalTypeUser                      = "user"
	PrincipalTypeGroup                     = "group"
	AccessModeMissingRequiredError         = "accessMode=MissingRequired"
	NotNullableError                       = "code=NotNullable"
	AccessModeFieldError                   = "fieldName=accessMode"
	InvalidOptionError                     = "code=InvalidOption"
	NameIDFormatFieldError                 = "fieldName=nameIDFormat"
	SignatureMethodFieldError              = "fieldName=signatureMethod"
	PermissionDeniedError                  = "PermissionDenied"
	LocalPrincipalPrefix                   = "local://"
	TerraformWorkspacePermissions          = 0o700
	AuthProviderPort                       = 389
)

var samlProviders = map[string]saml.Provider{
	KeycloakSAML: saml.KeycloakSAML,
	GenericSAML:  saml.GenericSAML,
}

var oidcProviders = map[string]oidcprovider.Provider{
	KeycloakOIDC: oidcprovider.KeycloakOIDC,
	Cognito:      oidcprovider.Cognito,
}

var authConfigTypes = map[string]string{
	OpenLdap:        v3.OpenLdapConfigType,
	ActiveDirectory: v3.ActiveDirectoryConfigType,
	KeycloakSAML:    v3.KeyCloakConfigType,
	GenericSAML:     v3.GenericSAMLConfigType,
	KeycloakOIDC:    v3.KeyCloakOIDCConfigType,
	Cognito:         oidcprovider.Cognito.ConfigType,
}

type User struct {
	Username      string
	Password      string
	PrincipalName string
}

// PrincipalNameOf returns the name a user's principal ID is built from
func PrincipalNameOf(user User) string {
	if user.PrincipalName != "" {
		return user.PrincipalName
	}

	return user.Username
}

// AuthConfig is a generic struct for auth provider configuration
type AuthConfig struct {
	Group             string `yaml:"group"`
	Users             []User `yaml:"users"`
	NestedGroup       string `yaml:"nestedGroup"`
	NestedUsers       []User `yaml:"nestedUsers"`
	DoubleNestedGroup string `yaml:"doubleNestedGroup"`
	DoubleNestedUsers []User `yaml:"doubleNestedUsers"`
	TripleNestedGroup string `yaml:"tripleNestedGroup"`
	TripleNestedUsers []User `yaml:"tripleNestedUsers"`
	NoGroupUser       User   `yaml:"noGroupUser"`
}

type ExternalAuthConfig struct {
	Group             string `yaml:"group"`
	Users             []User `yaml:"users"`
	ExcludedUsers     []User `yaml:"excludedUsers"`
	NestedGroup       string `yaml:"nestedGroup"`
	NestedUsers       []User `yaml:"nestedUsers"`
	DoubleNestedGroup string `yaml:"doubleNestedGroup"`
	DoubleNestedUsers []User `yaml:"doubleNestedUsers"`
}

// SetupAuthenticatedSession enables the auth provider, logs in as the admin user, and returns a new session and client
func SetupAuthenticatedSession(client *rancher.Client, baseSession *session.Session, adminUser *v3.User, providerName string) (*session.Session, *rancher.Client, error) {
	err := EnsureAuthProviderEnabled(client, providerName)
	if err != nil {
		return nil, nil, err
	}

	authSession := baseSession.NewSession()
	newClient, err := client.WithSession(authSession)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create client with new session: %w", err)
	}
	authAdmin, err := LoginAsAuthUser(newClient, adminUser, providerName)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to authenticate admin: %w", err)
	}
	return authSession, authAdmin, nil
}

// WaitForAuthProviderAnnotationUpdate polls the auth config until the cleanup annotation reaches the expected value
func WaitForAuthProviderAnnotationUpdate(client *rancher.Client, providerName, expectedAnnotation string) (*v3.AuthConfig, error) {
	var authConfig *v3.AuthConfig

	err := kwait.PollUntilContextTimeout(context.Background(), defaults.FiveHundredMillisecondTimeout, defaults.FiveMinuteTimeout, false, func(context.Context) (bool, error) {
		newConfig, err := client.Management.AuthConfig.ByID(providerName)
		if err != nil {
			return false, nil
		}

		if newConfig.Annotations == nil {
			return false, nil
		}

		val, ok := newConfig.Annotations[AuthProvCleanupAnnotationKey]
		if ok && val == expectedAnnotation {
			authConfig = newConfig
			return true, nil
		}
		return false, nil
	})

	if err != nil {
		return nil, err
	}

	return authConfig, nil
}

// LoginAsAuthUser authenticates a user with the specified auth provider and returns an authenticated client
func LoginAsAuthUser(client *rancher.Client, user *v3.User, providerName string) (*rancher.Client, error) {
	var userEnabled = true
	user.Enabled = &userEnabled

	if samlProvider, isSAML := samlProviders[providerName]; isSAML {
		return client.AsSAMLUser(user, samlProvider)
	}

	if oidcProvider, isOIDC := oidcProviders[providerName]; isOIDC {
		return client.AsOIDCUser(user, oidcProvider)
	}

	return client.AsAuthUser(user, auth.Provider(providerName))
}

// NewPrincipalID constructs a principal ID string in the format required by the auth provider
func NewPrincipalID(authConfigID, principalType, name, userSearchBase, groupSearchBase string) string {
	_, isSAML := samlProviders[authConfigID]
	_, isOIDC := oidcProviders[authConfigID]

	if isSAML || isOIDC {
		return FormatPrincipalID(authConfigID, principalType, name)
	}

	baseDN := userSearchBase

	if principalType == PrincipalTypeGroup {
		baseDN = groupSearchBase
	}

	cnAttribute := "cn"
	if authConfigID == ActiveDirectory {
		cnAttribute = "CN"
	}
	return fmt.Sprintf("%s_%s://%s=%s,%s", authConfigID, principalType, cnAttribute, name, baseDN)
}

// AuthUserDistinguishedName returns the directory name the auth provider builds a user's principal ID from
func AuthUserDistinguishedName(authConfigID, username, userSearchBase, groupSearchBase string) string {
	principalID := NewPrincipalID(authConfigID, PrincipalTypeUser, username, userSearchBase, groupSearchBase)

	return strings.TrimPrefix(principalID, fmt.Sprintf("%s_%s://", authConfigID, PrincipalTypeUser))
}

// NewAuthConfigWithAccessMode retrieves the current auth config and returns both the existing config and an updated version with the specified access mode
func NewAuthConfigWithAccessMode(client *rancher.Client, authConfigID, accessMode string, allowedPrincipalIDs []string) (existing, updates *v3.AuthConfig, err error) {

	existing, err = client.Management.AuthConfig.ByID(authConfigID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to retrieve auth config: %w", err)
	}

	copyVal := *existing
	updates = &copyVal

	updates.AccessMode = accessMode

	if allowedPrincipalIDs != nil {
		updates.AllowedPrincipalIDs = append([]string{}, allowedPrincipalIDs...)
	} else {
		updates.AllowedPrincipalIDs = append([]string{}, existing.AllowedPrincipalIDs...)
	}

	return existing, updates, nil
}

// VerifyUserLogins attempts to authenticate each user in the provided list and verifies that the login succeeds or fails as expected
func VerifyUserLogins(authAdmin *rancher.Client, providerName string, users []User, description string, shouldSucceed bool) error {
	for _, userInfo := range users {
		user := &v3.User{
			Username: userInfo.Username,
			Password: userInfo.Password,
		}

		_, err := LoginAsAuthUser(authAdmin, user, providerName)

		if shouldSucceed && err != nil {
			return fmt.Errorf("user [%v] should be able to login (%s): %w", userInfo.Username, description, err)
		}

		if !shouldSucceed && err == nil {
			return fmt.Errorf("user [%v] should NOT be able to login (%s)", userInfo.Username, description)
		}
	}

	return nil
}

// EnsureAuthConfigPresent creates the auth config record for the specified provider when the Rancher server holds none
func EnsureAuthConfigPresent(client *rancher.Client, providerName string) error {
	configType, supported := authConfigTypes[providerName]
	if !supported {
		return fmt.Errorf("unsupported auth provider: %s", providerName)
	}

	return authconfigsapi.EnsureAuthConfigExists(client, providerName, configType)
}

// EnsureAuthProviderEnabled enables the specified auth provider and waits for it to be ready
func EnsureAuthProviderEnabled(client *rancher.Client, providerName string) error {
	if err := EnsureAuthConfigPresent(client, providerName); err != nil {
		return err
	}

	enabled, err := authconfigsapi.AuthConfigEnabled(client, providerName)
	if err != nil {
		return err
	}

	if enabled {
		return nil
	}

	switch providerName {
	case OpenLdap:
		err = client.Auth.OLDAP.Enable()
	case ActiveDirectory:
		err = client.Auth.ActiveDirectory.Enable()
	case KeycloakSAML:
		err = enableKeycloakSAML(client)
	case GenericSAML:
		err = enableGenericSAML(client)
	case KeycloakOIDC:
		err = enableKeycloakOIDC(client)
	case Cognito:
		err = enableCognito(client)
	default:
		return fmt.Errorf("unsupported auth provider: %s", providerName)
	}

	if err != nil {
		return fmt.Errorf("failed to enable auth provider %s: %w", providerName, err)
	}

	_, err = WaitForAuthProviderAnnotationUpdate(client, providerName, AuthProvCleanupAnnotationValUnlocked)
	return err
}

// EnsureAuthProviderDisabled turns the given auth provider off when it is on
func EnsureAuthProviderDisabled(client *rancher.Client, providerName string) error {
	enabled, err := authconfigsapi.AuthConfigEnabled(client, providerName)
	if err != nil {
		return err
	}

	if !enabled {
		return nil
	}

	switch providerName {
	case OpenLdap:
		err = client.Auth.OLDAP.Disable()
	case ActiveDirectory:
		err = client.Auth.ActiveDirectory.Disable()
	case KeycloakSAML:
		err = client.Auth.KeycloakSAML.Disable()
	case GenericSAML:
		err = client.Auth.GenericSAML.Disable()
	case KeycloakOIDC:
		err = client.Auth.KeycloakOIDC.Disable()
	case Cognito:
		err = client.Auth.Cognito.Disable()
	default:
		return fmt.Errorf("unsupported auth provider: %s", providerName)
	}

	if err != nil {
		return fmt.Errorf("failed to disable auth provider %s: %w", providerName, err)
	}

	return nil
}

// DisableAuthProviderAndWait disables the auth provider when it is enabled and waits for Rancher to lock its auth config
func DisableAuthProviderAndWait(client *rancher.Client, providerName string) error {
	enabled, err := authconfigsapi.AuthConfigEnabled(client, providerName)
	if err != nil || !enabled {
		return err
	}

	if err := EnsureAuthProviderDisabled(client, providerName); err != nil {
		return err
	}

	_, err = WaitForAuthProviderAnnotationUpdate(client, providerName, AuthProvCleanupAnnotationValLocked)

	return err
}

// LogoutAll ends the session at the provider's identity provider and returns the address the browser is sent to
func LogoutAll(client *rancher.Client, providerName string) (string, error) {
	rancherAPIHost := rancherAPIHostFromConfig(client)
	if rancherAPIHost == "" {
		return "", fmt.Errorf("the rancher config names no host, the identity provider sends the browser back "+
			"to it after it ends the %s session, so it must be set", providerName)
	}

	return authext.LogoutAll(client, rancherAPIHost)
}

// CaptureAccessModeRestore records the access mode and allowed principals of the provider and returns a function that puts them back
func CaptureAccessModeRestore(client *rancher.Client, providerName string) (func() error, error) {
	authConfig, err := client.WranglerContext.Mgmt.AuthConfig().Get(providerName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("reading the access mode of %s: %w", providerName, err)
	}

	accessMode := authConfig.AccessMode
	allowedPrincipalIDs := slices.Clone(authConfig.AllowedPrincipalIDs)

	return func() error {
		_, err := UpdateAccessMode(client, providerName, accessMode, allowedPrincipalIDs)

		return err
	}, nil
}

// WaitForNamespaceReady polls until the namespace is available within the specified timeout
func WaitForNamespaceReady(client *rancher.Client, namespaceName string) error {
	return kwait.PollUntilContextTimeout(context.Background(), defaults.FiveSecondTimeout, defaults.OneMinuteTimeout, false, func(context.Context) (bool, error) {
		_, err := client.WranglerContext.Core.Namespace().Get(namespaceName, metav1.GetOptions{})
		if err != nil {
			if errors.IsNotFound(err) {
				return false, nil
			}
			return false, fmt.Errorf("failed to get namespace %s: %w", namespaceName, err)
		}
		return true, nil
	})
}

// GetGroupPrincipalID constructs a group principal ID using the provider's configuration
func GetGroupPrincipalID(providerName, groupName, userSearchBase, groupSearchBase string) string {
	return NewPrincipalID(providerName, PrincipalTypeGroup, groupName, userSearchBase, groupSearchBase)
}

// GetUserPrincipalID constructs a user principal ID using the provider's configuration
func GetUserPrincipalID(providerName, username, userSearchBase, groupSearchBase string) string {
	return NewPrincipalID(providerName, PrincipalTypeUser, username, userSearchBase, groupSearchBase)
}

// GetExternalGroupPrincipalID constructs a group principal ID for an external auth provider
func GetExternalGroupPrincipalID(providerName, groupName string) string {
	return GetGroupPrincipalID(providerName, groupName, "", "")
}

// GetExternalUserPrincipalID constructs a user principal ID for an external auth provider
func GetExternalUserPrincipalID(providerName string, user User) string {
	return GetUserPrincipalID(providerName, PrincipalNameOf(user), "", "")
}

// UpdateAccessMode updates the auth config to the specified access mode with optional allowed principal IDs
func UpdateAccessMode(client *rancher.Client, providerName, accessMode string, allowedPrincipalIDs []string) (*v3.AuthConfig, error) {
	var updateAccessMode func(string, []string) error

	switch providerName {
	case KeycloakSAML:
		updateAccessMode = client.Auth.KeycloakSAML.UpdateAccessMode
	case GenericSAML:
		updateAccessMode = client.Auth.GenericSAML.UpdateAccessMode
	case KeycloakOIDC:
		updateAccessMode = client.Auth.KeycloakOIDC.UpdateAccessMode
	case Cognito:
		updateAccessMode = client.Auth.Cognito.UpdateAccessMode
	}

	if updateAccessMode != nil {
		if err := updateAccessMode(accessMode, allowedPrincipalIDs); err != nil {
			return nil, fmt.Errorf("failed to update auth config to access mode %s: %w", accessMode, err)
		}

		return client.Management.AuthConfig.ByID(providerName)
	}

	existing, updates, err := NewAuthConfigWithAccessMode(client, providerName, accessMode, allowedPrincipalIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to prepare auth config with access mode %s: %w", accessMode, err)
	}
	var updatedConfig *v3.AuthConfig
	switch providerName {
	case OpenLdap:
		updatedConfig, err = client.Auth.OLDAP.Update(existing, updates)
	case ActiveDirectory:
		updatedConfig, err = client.Auth.ActiveDirectory.Update(existing, updates)
	default:
		return nil, fmt.Errorf("unsupported auth provider for update: %s", providerName)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to update auth config to access mode %s: %w", accessMode, err)
	}
	return updatedConfig, nil
}

// SetupRequiredAccessModePrincipals creates cluster role binding and prepares principal IDs for required access mode tests
func SetupRequiredAccessModePrincipals(authAdmin *rancher.Client, clusterID string, authConfig *AuthConfig, providerName, userSearchBase, groupSearchBase string) ([]string, error) {
	groupPrincipalID := GetGroupPrincipalID(providerName, authConfig.Group, userSearchBase, groupSearchBase)
	_, err := rbacapi.CreateGroupClusterRoleTemplateBinding(authAdmin, clusterID, groupPrincipalID, rbac.ClusterMember.String())
	if err != nil {
		return nil, fmt.Errorf("failed to create cluster role binding: %w", err)
	}

	principalIDs := []string{groupPrincipalID}

	for _, v := range authConfig.Users {
		userPrincipal := GetUserPrincipalID(providerName, v.Username, userSearchBase, groupSearchBase)
		principalIDs = append(principalIDs, userPrincipal)
	}
	return principalIDs, nil
}

// SetupExternalRequiredAccessModePrincipals grants a group cluster access and returns the principal IDs that have to be allowed for that group and its members to sign in
func SetupExternalRequiredAccessModePrincipals(authAdmin *rancher.Client, clusterID string, authConfig *ExternalAuthConfig, providerName string) ([]string, error) {
	groupPrincipalID := GetGroupPrincipalID(providerName, authConfig.Group, "", "")

	_, err := rbacapi.CreateGroupClusterRoleTemplateBinding(authAdmin, clusterID, groupPrincipalID, rbac.ClusterMember.String())
	if err != nil {
		return nil, fmt.Errorf("failed to create cluster role binding: %w", err)
	}

	principalIDs := []string{groupPrincipalID}

	for _, v := range authConfig.Users {
		principalIDs = append(principalIDs, GetUserPrincipalID(providerName, PrincipalNameOf(v), "", ""))
	}

	return principalIDs, nil
}

// FormatPrincipalID joins a provider, principal type and value into a principal ID
func FormatPrincipalID(authConfigID, principalType, value string) string {
	return fmt.Sprintf("%s_%s://%s", authConfigID, principalType, value)
}

// ProviderServer returns the hostname of an auth provider server, falling back to its IP when no hostname is configured
func ProviderServer(hostname, ip string) string {
	if hostname != "" {
		return hostname
	}

	return ip
}

func submitTestAndApply(client *rancher.Client, schema, provider string, input any) error {
	url := fmt.Sprintf("%s/%s/%s?action=testAndApply", client.Management.Opts.URL, schema, provider)

	var response map[string]any

	return client.Management.Ops.DoModify(http.MethodPost, url, input, &response)
}
