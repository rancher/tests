package defaults

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	secrettypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
	"github.com/aws/smithy-go"
	"github.com/rancher/shepherd/extensions/cloudcredentials"
	"github.com/rancher/shepherd/extensions/defaults/providers"
	"github.com/rancher/shepherd/pkg/config/operations"
	"github.com/sirupsen/logrus"
)

const runLocalEnvVar = "RUN_LOCAL"

var awsSecretPlaceholderRegex = regexp.MustCompile(`<([^<>]+)>`)

func LoadSecretsManagerDefaults(cattleConfig map[string]any) (map[string]any, error) {
	credentialSpec := cloudcredentials.LoadCloudCredential(providers.AWS)
	if credentialSpec.AmazonEC2CredentialConfig == nil ||
		credentialSpec.AmazonEC2CredentialConfig.DefaultRegion == "" {
		logrus.Warning("Unable to load Secrets Manager defaults: AWS region is not configured in cattle config")
		return cattleConfig, nil
	}

	awsCredentials := *credentialSpec.AmazonEC2CredentialConfig

	output, err := operations.DeepCopyMap(cattleConfig)
	if err != nil {
		return nil, err
	}

	ctx := context.Background()

	// Use default credentials
	loadOptions := []func(*awsconfig.LoadOptions) error{
		awsconfig.WithRegion(awsCredentials.DefaultRegion),
	}

	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, loadOptions...)
	if err != nil {
		return nil, err
	}

	runLocal, _ := strconv.ParseBool(os.Getenv(runLocalEnvVar))
	hasStaticCreds := awsCredentials.AccessKey != "" && awsCredentials.SecretKey != ""

	if runLocal && !hasStaticCreds {
		logrus.Warningf("%s is set but no static AWS credentials are in the cattle config; falling back to default credentials", runLocalEnvVar)
	}

	if runLocal && hasStaticCreds {
		logrus.Debugf("%s is set, using static credentials from config", runLocalEnvVar)
		awsCfg.Credentials = credentials.NewStaticCredentialsProvider(
			awsCredentials.AccessKey,
			awsCredentials.SecretKey,
			"",
		)

		if _, err := awsCfg.Credentials.Retrieve(ctx); err != nil {
			return nil, fmt.Errorf("failed to use static credentials from config: %w", err)
		}
	} else if _, err := awsCfg.Credentials.Retrieve(ctx); err == nil {
		logrus.Debugf("Using AWS credentials from default chain")
	} else if awsCredentials.AccessKey != "" && awsCredentials.SecretKey != "" {
		logrus.Debugf("Default credential chain failed, using static credentials from config")
		awsCfg.Credentials = credentials.NewStaticCredentialsProvider(
			awsCredentials.AccessKey,
			awsCredentials.SecretKey,
			"",
		)

		if _, err := awsCfg.Credentials.Retrieve(ctx); err != nil {
			return nil, fmt.Errorf("failed to use static credentials from config: %w", err)
		}
	} else {
		logrus.Warningf("Unable to load Secrets Manager defaults: AWS credentials are not available")
		return cattleConfig, nil
	}

	secretsClient := secretsmanager.NewFromConfig(awsCfg)
	secretCache := map[string]any{}

	resolvedValue, err := resolveAWSSecretsInValue(ctx, secretsClient, output, secretCache, "")
	if err != nil && isExpiredTokenError(err) && awsCredentials.AccessKey != "" && awsCredentials.SecretKey != "" {
		logrus.Warning("Default AWS credentials expired while reading Secrets Manager values; retrying with static config credentials")

		retryInput, copyErr := operations.DeepCopyMap(cattleConfig)
		if copyErr != nil {
			return nil, copyErr
		}

		staticCfg, cfgErr := awsconfig.LoadDefaultConfig(
			ctx,
			awsconfig.WithRegion(awsCredentials.DefaultRegion),
			awsconfig.WithCredentialsProvider(
				credentials.NewStaticCredentialsProvider(awsCredentials.AccessKey, awsCredentials.SecretKey, ""),
			),
		)
		if cfgErr != nil {
			return nil, cfgErr
		}

		resolvedValue, err = resolveAWSSecretsInValue(ctx, secretsmanager.NewFromConfig(staticCfg), retryInput, map[string]any{}, "")
	}

	if err != nil {
		return nil, err
	}

	resolvedConfig, ok := resolvedValue.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("resolved cattle config is not a map")
	}

	return resolvedConfig, nil
}

func isExpiredTokenError(err error) bool {
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return false
	}

	return apiErr.ErrorCode() == "ExpiredTokenException"
}

func resolveAWSSecretsInValue(ctx context.Context, client *secretsmanager.Client, value any, cache map[string]any, path string) (any, error) {
	switch typedValue := value.(type) {
	case map[string]any:
		for key, nestedValue := range typedValue {
			childPath := key
			if path != "" {
				childPath = path + "." + key
			}
			resolvedNestedValue, err := resolveAWSSecretsInValue(ctx, client, nestedValue, cache, childPath)
			if err != nil {
				return nil, err
			}

			typedValue[key] = resolvedNestedValue
		}

		return typedValue, nil
	case []any:
		resolvedList := make([]any, 0, len(typedValue))

		for index, listValue := range typedValue {
			resolvedListValue, err := resolveAWSSecretsInValue(ctx, client, listValue, cache, fmt.Sprintf("%s[%d]", path, index))
			if err != nil {
				return nil, err
			}

			// If the list element is exactly one placeholder and resolves to a list,
			if IsSinglePlaceholderString(listValue) {
				switch listTypedValue := resolvedListValue.(type) {
				case []any:
					resolvedList = append(resolvedList, listTypedValue...)
					continue
				case []string:
					for _, value := range listTypedValue {
						resolvedList = append(resolvedList, value)
					}
					continue
				}
			}

			resolvedList = append(resolvedList, resolvedListValue)
		}

		return resolvedList, nil
	case string:
		return resolveSecretPlaceholdersInString(ctx, client, typedValue, cache, path)
	default:
		return value, nil
	}
}

// IsSinglePlaceholderString reports whether value is exactly one placeholder string.
func IsSinglePlaceholderString(value any) bool {
	typedValue, ok := value.(string)
	if !ok {
		return false
	}

	matches := awsSecretPlaceholderRegex.FindAllStringSubmatch(typedValue, -1)
	return len(matches) == 1 && typedValue == matches[0][0]
}

func resolveSecretPlaceholdersInString(ctx context.Context, client *secretsmanager.Client, value string, cache map[string]any, path string) (any, error) {
	matches := awsSecretPlaceholderRegex.FindAllStringSubmatch(value, -1)
	if len(matches) == 0 {
		return value, nil
	}

	// If the entire string is exactly one placeholder, return the typed value directly to preserve its type.
	if len(matches) == 1 && value == matches[0][0] {
		secretName := matches[0][1]
		secretValue, exists, err := getSecretValueByName(ctx, client, secretName, cache)
		if err != nil {
			return nil, err
		}
		if !exists {
			logrus.WithFields(logrus.Fields{"path": path, "secret": secretName}).
				Warning("Secrets Manager value not found; placeholder left unresolved")
			return value, nil
		}
		return secretValue, nil
	}

	// Multiple or embedded placeholders: perform string substitution.
	resolvedValue := value
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}

		secretName := match[1]
		placeholder := match[0]

		secretValue, exists, err := getSecretValueByName(ctx, client, secretName, cache)
		if err != nil {
			return "", err
		}

		if !exists {
			logrus.WithFields(logrus.Fields{"path": path, "secret": secretName}).
				Warning("Secrets Manager value not found; placeholder left unresolved")
			continue
		}

		resolvedValue = strings.ReplaceAll(resolvedValue, placeholder, fmt.Sprintf("%v", secretValue))
	}

	return resolvedValue, nil
}

func getSecretValueByName(ctx context.Context, client *secretsmanager.Client, secretName string, cache map[string]any) (any, bool, error) {
	if cachedValue, ok := cache[secretName]; ok {
		return cachedValue, true, nil
	}

	output, err := client.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{SecretId: aws.String(secretName)})
	if err != nil {
		var notFoundErr *secrettypes.ResourceNotFoundException
		if errors.As(err, &notFoundErr) {
			return nil, false, nil
		}

		secretErr := fmt.Errorf("failed to load secret %q: %w", secretName, err)
		logrus.WithField("secret", secretName).Error(secretErr)
		return nil, false, secretErr
	}

	rawSecret := ""
	if output.SecretString != nil {
		rawSecret = *output.SecretString
	} else if output.SecretBinary != nil {
		rawSecret = string(output.SecretBinary)
	}

	// Attempt to parse as JSON and extract the "value" key to preserve the secret's type.
	var jsonValue map[string]any
	if err := json.Unmarshal([]byte(rawSecret), &jsonValue); err == nil {
		if v, ok := jsonValue["value"]; ok {
			cache[secretName] = v
			return v, true, nil
		}
	}

	cache[secretName] = rawSecret
	return rawSecret, true, nil
}
