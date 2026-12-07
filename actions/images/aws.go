package images

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/request"
	"github.com/aws/aws-sdk-go/service/ec2"
	rancherEc2 "github.com/rancher/shepherd/clients/ec2"
	"github.com/rancher/shepherd/extensions/cloudcredentials"
)

//go:embed aws.pkr.hcl
var imagePackerTemplate []byte

const (
	imageBuildInstanceType      = "t3a.medium"
	imageBuildInstanceTypeArm64 = "t4g.medium"
)

func imageClient(credential cloudcredentials.CloudCredential) (*rancherEc2.Client, error) {
	if credential.AmazonEC2CredentialConfig == nil || credential.AmazonEC2CredentialConfig.DefaultRegion == "" {
		return nil, fmt.Errorf("AWS credentials and region are required")
	}

	return rancherEc2.NewClientFromConfig(credential.AmazonEC2CredentialConfig)
}

// AWSImagePackerConfig returns the packer template and variables used to build an updated AMI.
func AWSImagePackerConfig(credential cloudcredentials.CloudCredential, job Job) (PackerConfig, error) {
	client, err := imageClient(credential)
	if err != nil {
		return PackerConfig{}, err
	}
	out, err := client.SVC.DescribeImages(&ec2.DescribeImagesInput{ImageIds: aws.StringSlice([]string{job.BaseImageID})})
	if err != nil || len(out.Images) != 1 {
		return PackerConfig{}, fmt.Errorf("describing base image %s: %v", job.BaseImageID, err)
	}
	instanceType := imageBuildInstanceType
	if aws.StringValue(out.Images[0].Architecture) == ec2.ArchitectureValuesArm64 {
		instanceType = imageBuildInstanceTypeArm64
	}
	if job.InstanceType != "" {
		instanceType = job.InstanceType
	}

	hcl := func(v any) string {
		b, _ := json.Marshal(v)
		return strings.NewReplacer("${", "$${", "%{", "%%{").Replace(string(b))
	}

	return PackerConfig{
		Template: imagePackerTemplate,
		Vars: map[string]string{
			"region":               credential.AmazonEC2CredentialConfig.DefaultRegion,
			"source_ami":           job.BaseImageID,
			"ami_name":             job.Name,
			"instance_type":        instanceType,
			"ssh_username":         job.SSHUser,
			"ssh_keypair_name":     job.SSHKeyName,
			"ssh_private_key_file": job.SSHPrivateKeyFile,
			"run_id":               job.RunID,
			"sudo_password":        job.SudoPassword,
			"scripts_dir":          job.ScriptsDir,
			"script_env":           hcl(job.ScriptEnv),
			"immutable_steps":      strconv.Itoa(job.ImmutableSteps),
		},
		Env: map[string]string{
			"AWS_ACCESS_KEY_ID":     credential.AmazonEC2CredentialConfig.AccessKey,
			"AWS_SECRET_ACCESS_KEY": credential.AmazonEC2CredentialConfig.SecretKey,
			"AWS_SESSION_TOKEN":     "",
		},
	}, nil
}

// RenameAWSImage gives the AMI built by packer a new name. artifact is packer's artifact ID
// ("<region>:<ami-id>"). AWS can't rename an AMI, so it is copied under the new name (with the given
// description) and the original image and its snapshots are deleted. It returns the ID of the renamed copy.
func RenameAWSImage(credential cloudcredentials.CloudCredential, artifact, newName, description string) (string, error) {
	client, err := imageClient(credential)
	if err != nil {
		return "", err
	}
	_, id, ok := strings.Cut(artifact, ":")
	if !ok {
		return "", fmt.Errorf("unexpected packer artifact %q, expected <region>:<ami-id>", artifact)
	}

	original, err := client.SVC.DescribeImages(&ec2.DescribeImagesInput{ImageIds: aws.StringSlice([]string{id})})
	if err != nil || len(original.Images) != 1 {
		return "", fmt.Errorf("describing image %s: %v", id, err)
	}

	copyInput := &ec2.CopyImageInput{
		Name:          aws.String(newName),
		SourceImageId: aws.String(id),
		SourceRegion:  aws.String(credential.AmazonEC2CredentialConfig.DefaultRegion),
	}
	if description != "" {
		copyInput.Description = aws.String(description)
	}
	copied, err := client.SVC.CopyImage(copyInput)
	if err != nil {
		return "", fmt.Errorf("copying image %s as %q: %w", id, newName, err)
	}
	newID := aws.StringValue(copied.ImageId)

	if err := client.SVC.WaitUntilImageAvailableWithContext(aws.BackgroundContext(),
		&ec2.DescribeImagesInput{ImageIds: aws.StringSlice([]string{newID})},
		request.WithWaiterMaxAttempts(120)); err != nil {
		return "", fmt.Errorf("waiting for copy %s of image %s: %w", newID, id, err)
	}

	if _, err := client.SVC.DeregisterImage(&ec2.DeregisterImageInput{ImageId: aws.String(id)}); err != nil {
		return newID, fmt.Errorf("deregistering original image %s (renamed copy is %s): %w", id, newID, err)
	}
	for _, mapping := range original.Images[0].BlockDeviceMappings {
		if mapping.Ebs == nil || mapping.Ebs.SnapshotId == nil {
			continue
		}
		if _, err := client.SVC.DeleteSnapshot(&ec2.DeleteSnapshotInput{SnapshotId: mapping.Ebs.SnapshotId}); err != nil {
			return newID, fmt.Errorf("deleting snapshot %s of original image %s (renamed copy is %s): %w",
				aws.StringValue(mapping.Ebs.SnapshotId), id, newID, err)
		}
	}

	return newID, nil
}
