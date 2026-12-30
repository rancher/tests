package auth

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	authnv1 "k8s.io/api/authentication/v1"

	"github.com/rancher/norman/httperror"
	"github.com/rancher/norman/types"
	"github.com/rancher/shepherd/clients/rancher"
	shepherdauth "github.com/rancher/shepherd/clients/rancher/auth"
	v3 "github.com/rancher/shepherd/clients/rancher/generated/management/v3"
	"github.com/rancher/shepherd/extensions/defaults"
	"github.com/rancher/shepherd/pkg/clientbase"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kwait "k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

// searchPrincipals runs the /v3/principals search for the given name, restricted to principalType when it is not empty.
func searchPrincipals(client *rancher.Client, name, principalType string) ([]v3.Principal, error) {
	collection, err := client.Management.Principal.List(&types.ListOpts{})
	if err != nil {
		return nil, fmt.Errorf("failed to list principals: %w", err)
	}
	result, err := client.Management.Principal.CollectionActionSearch(collection, &v3.SearchPrincipalsInput{
		Name:          name,
		PrincipalType: principalType,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to search principals for %q: %w", name, err)
	}
	return result.Data, nil
}

// VerifyPrincipalNotLocal polls the /v3/principals search for the given name and returns an error if any returned principal is from the local provider.
func VerifyPrincipalNotLocal(client *rancher.Client, name string) error {
	var localErr, callErr error
	_ = kwait.PollUntilContextTimeout(
		context.Background(),
		defaults.FiveSecondTimeout,
		defaults.TenSecondTimeout,
		true,
		func(ctx context.Context) (bool, error) {
			principals, err := searchPrincipals(client, name, "")
			if err != nil {
				callErr = err
				return false, err
			}
			for i := range principals {
				if principals[i].Provider == shepherdauth.LocalAuth.String() {
					localErr = fmt.Errorf("principal search for %q returned a local principal (id=%s, type=%s); externally-provisioned principals must not appear as local", name, principals[i].ID, principals[i].PrincipalType)
					return false, localErr
				}
			}
			return len(principals) > 0, nil
		},
	)
	if localErr != nil {
		return localErr
	}
	return callErr
}

// VerifyPrincipalSearchReturnsID runs the /v3/principals search for the given name and returns an error if none of the returned principals carry the expected principal ID.
func VerifyPrincipalSearchReturnsID(client *rancher.Client, name, expectedPrincipalID string) error {
	principals, err := searchPrincipals(client, name, "")
	if err != nil {
		return err
	}

	returnedIDs := make([]string, 0, len(principals))
	for i := range principals {
		if strings.EqualFold(principals[i].ID, expectedPrincipalID) {
			return nil
		}
		returnedIDs = append(returnedIDs, principals[i].ID)
	}

	return fmt.Errorf("principal search for %q did not return %q; returned %v", name, expectedPrincipalID, returnedIDs)
}

// VerifyPrincipalSearchByTypeReturnsOnly runs the /v3/principals search restricted to principalType and returns an error if the expected principal ID is missing or any returned principal has a different type.
func VerifyPrincipalSearchByTypeReturnsOnly(client *rancher.Client, name, principalType, expectedPrincipalID string) error {
	principals, err := searchPrincipals(client, name, principalType)
	if err != nil {
		return err
	}

	found := false
	for i := range principals {
		if principals[i].PrincipalType != principalType {
			return fmt.Errorf("principal search for %q restricted to type %q returned %q of type %q", name, principalType, principals[i].ID, principals[i].PrincipalType)
		}
		if strings.EqualFold(principals[i].ID, expectedPrincipalID) {
			found = true
		}
	}

	if !found {
		return fmt.Errorf("principal search for %q restricted to type %q did not return %q", name, principalType, expectedPrincipalID)
	}

	return nil
}

// VerifyPrincipalSearchExcludesProvider runs the /v3/principals search for the given name and returns an error if any returned principal belongs to the given provider.
func VerifyPrincipalSearchExcludesProvider(client *rancher.Client, name, provider string) error {
	principals, err := searchPrincipals(client, name, "")
	if err != nil {
		return err
	}

	for i := range principals {
		if principals[i].Provider == provider {
			return fmt.Errorf("principal search for %q returned principal %q while provider %q should contribute no results", name, principals[i].ID, provider)
		}
	}

	return nil
}

// VerifyPrincipalByID resolves a principal through /v3/principals/<id> and returns an error if the lookup fails or the resolved principal does not match the expected provider and type.
func VerifyPrincipalByID(client *rancher.Client, principalID, expectedProvider, expectedPrincipalType string) error {
	principal, err := client.Management.Principal.ByID(url.PathEscape(principalID))
	if err != nil {
		return fmt.Errorf("failed to resolve principal %q: %w", principalID, err)
	}

	if principal.Provider != expectedProvider {
		return fmt.Errorf("principal %q resolved to provider %q, expected %q", principalID, principal.Provider, expectedProvider)
	}

	if principal.PrincipalType != expectedPrincipalType {
		return fmt.Errorf("principal %q resolved to type %q, expected %q", principalID, principal.PrincipalType, expectedPrincipalType)
	}

	if principal.Name == "" {
		return fmt.Errorf("principal %q resolved with an empty display name", principalID)
	}

	return nil
}

// VerifyPrincipalIsLocal runs the /v3/principals search for the given name and returns an error if no local principal is returned.
func VerifyPrincipalIsLocal(client *rancher.Client, name string) error {
	principals, err := searchPrincipals(client, name, "")
	if err != nil {
		return err
	}
	for i := range principals {
		if principals[i].Provider == shepherdauth.LocalAuth.String() {
			return nil
		}
	}
	return fmt.Errorf("principal search for %q returned no local principal; a local user must still surface as local", name)
}

// VerifyProviderDisabled waits for the auth config to report the provider disabled with its cleanup annotation locked
func VerifyProviderDisabled(client *rancher.Client, providerName string) error {
	authConfig, err := WaitForAuthProviderAnnotationUpdate(client, providerName, AuthProvCleanupAnnotationValLocked)
	if err != nil {
		return fmt.Errorf("timed out waiting for %s to report its cleanup annotation locked: %w", providerName, err)
	}

	if authConfig.Enabled {
		return fmt.Errorf("auth config %s still reports enabled after being disabled", providerName)
	}

	return nil
}

// VerifyProviderSessionRejected waits until a client authenticated through the provider can no longer reach the Rancher API
func VerifyProviderSessionRejected(authClient *rancher.Client) error {
	var lastErr error

	err := kwait.PollUntilContextTimeout(context.Background(), defaults.FiveSecondTimeout, defaults.TwoMinuteTimeout, false, func(context.Context) (bool, error) {
		_, listErr := authClient.Management.User.List(&types.ListOpts{})
		if listErr == nil {
			lastErr = fmt.Errorf("a session established through the provider still reaches the Rancher API after the provider was disabled")
			return false, nil
		}

		var apiError *clientbase.APIError
		if errors.As(listErr, &apiError) && (apiError.StatusCode == http.StatusUnauthorized || apiError.StatusCode == http.StatusForbidden) {
			return true, nil
		}

		lastErr = fmt.Errorf("listing users through the provider session failed for an unrelated reason: %w", listErr)

		return false, nil
	})

	if err != nil {
		return fmt.Errorf("timed out waiting for the provider session to be rejected: %w", lastErr)
	}

	return nil
}

// VerifyKubeAPIAuthLogged reports whether any kube-api-auth pod has gained every given reason since the baseline it was last read at
func VerifyKubeAPIAuthLogged(client *rancher.Client, clusterID string, baseline map[string]string, reasons ...string) error {
	current, err := KubeAPIAuthLogs(client, clusterID)
	if err != nil {
		return err
	}

	appended := strings.Builder{}

	for pod, logs := range current {
		appended.WriteString(logsSince(baseline[pod], logs))
		appended.WriteString("\n")
	}

	for _, reason := range reasons {
		if !strings.Contains(appended.String(), reason) {
			return fmt.Errorf("no %s pod gained an entry naming %q, which is where a request refused with an empty body says why", KubeAPIAuthDaemonSet, reason)
		}
	}

	return nil
}

func logsSince(baseline, current string) string {
	trimmed := strings.TrimRight(baseline, "\n")
	if trimmed == "" {
		return current
	}

	lines := strings.Split(trimmed, "\n")
	last := lines[len(lines)-1]

	if marker := strings.LastIndex(current, last); marker >= 0 {
		return current[marker+len(last):]
	}

	return current
}

// VerifyAPIError checks that err is a Rancher API error carrying the given status code and error code, and the exact message when one is given
func VerifyAPIError(err error, statusCode int, code, message string) error {
	var apiError *clientbase.APIError
	if !errors.As(err, &apiError) {
		return fmt.Errorf("expected a Rancher API error with status %d, got: %v", statusCode, err)
	}

	if apiError.StatusCode != statusCode {
		return fmt.Errorf("expected status %d, got %d: %s", statusCode, apiError.StatusCode, apiError.Body)
	}

	fields := ", " + apiError.Body + ", "
	if !strings.Contains(fields, ", code="+code+", ") {
		return fmt.Errorf("expected code %s, got: %s", code, apiError.Body)
	}

	if message != "" && !strings.Contains(fields, ", message="+message+", ") {
		return fmt.Errorf("expected message %q, got: %s", message, apiError.Body)
	}

	return nil
}

// VerifyLoginRefused checks that err is a login refusal carrying the given HTTP status
func VerifyLoginRefused(err error, statusCode int) error {
	var apiError *httperror.APIError
	if !errors.As(err, &apiError) {
		return fmt.Errorf("expected a login refusal with status %d, got: %v", statusCode, err)
	}

	if apiError.Code.Status != statusCode {
		return fmt.Errorf("expected login status %d, got %d: %v", statusCode, apiError.Code.Status, err)
	}

	return nil
}

// VerifySelfSubjectReviewExtras returns an error unless a SelfSubjectReview resolves to the user, carries every required extra and no extra outside the allowed ones
func VerifySelfSubjectReviewExtras(clientset kubernetes.Interface, username string, required, allowed []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), defaults.OneMinuteTimeout)
	defer cancel()

	review, err := clientset.AuthenticationV1().SelfSubjectReviews().Create(ctx, &authnv1.SelfSubjectReview{}, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("creating a SelfSubjectReview: %w", err)
	}

	userInfo := review.Status.UserInfo
	if userInfo.Username != username {
		return fmt.Errorf("the SelfSubjectReview resolved to %q where %q was expected", userInfo.Username, username)
	}

	for _, key := range required {
		if _, found := userInfo.Extra[key]; !found {
			return fmt.Errorf("the SelfSubjectReview carries no %q extra, it carries %v", key, slices.Sorted(maps.Keys(userInfo.Extra)))
		}
	}

	for key := range userInfo.Extra {
		if !slices.Contains(allowed, key) {
			return fmt.Errorf("the SelfSubjectReview carries the %q extra, which is outside %v", key, allowed)
		}
	}

	return nil
}
