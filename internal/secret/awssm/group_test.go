package awssm

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	awssm "github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
	"github.com/kanthorlabs/sag/internal/secret"
)

type recordingClient struct {
	fakeClient

	putIn    *awssm.PutSecretValueInput
	putOut   *awssm.PutSecretValueOutput
	putErr   error
	stageIn  *awssm.UpdateSecretVersionStageInput
	stageOut *awssm.UpdateSecretVersionStageOutput
	stageErr error
}

func (r *recordingClient) PutSecretValue(_ context.Context, params *awssm.PutSecretValueInput, _ ...func(*awssm.Options)) (*awssm.PutSecretValueOutput, error) {
	r.putIn = params
	if r.putErr != nil {
		return nil, r.putErr
	}
	if r.putOut == nil {
		return &awssm.PutSecretValueOutput{VersionId: aws.String("new-ver-1")}, nil
	}
	return r.putOut, nil
}

func (r *recordingClient) UpdateSecretVersionStage(_ context.Context, params *awssm.UpdateSecretVersionStageInput, _ ...func(*awssm.Options)) (*awssm.UpdateSecretVersionStageOutput, error) {
	r.stageIn = params
	if r.stageErr != nil {
		return nil, r.stageErr
	}
	if r.stageOut == nil {
		return &awssm.UpdateSecretVersionStageOutput{}, nil
	}
	return r.stageOut, nil
}

func TestWriteGroupCallOrder(t *testing.T) {
	rc := &recordingClient{}
	rc.putOut = &awssm.PutSecretValueOutput{VersionId: aws.String("ver-new-7x3q")}
	b := newBackend(rc)

	const item = "sag-test-sg-team"
	const oldToken = "ver-old-2p1k"
	blob := []byte(`{"orders.conn":"v"}`)

	if err := b.WriteGroup(context.Background(), item, oldToken, blob, nil); err != nil {
		t.Fatalf("WriteGroup: %v", err)
	}

	if rc.putIn == nil {
		t.Fatal("PutSecretValue was not called")
	}
	if aws.ToString(rc.putIn.SecretId) != item {
		t.Errorf("PutSecretValue SecretId = %q, want %q", aws.ToString(rc.putIn.SecretId), item)
	}
	if len(rc.putIn.VersionStages) != 1 || rc.putIn.VersionStages[0] != "SAGPENDING" {
		t.Errorf("PutSecretValue VersionStages = %v, want [SAGPENDING]", rc.putIn.VersionStages)
	}

	if rc.stageIn == nil {
		t.Fatal("UpdateSecretVersionStage was not called")
	}
	if aws.ToString(rc.stageIn.VersionStage) != "AWSCURRENT" {
		t.Errorf("stage VersionStage = %q, want AWSCURRENT", aws.ToString(rc.stageIn.VersionStage))
	}
	if aws.ToString(rc.stageIn.MoveToVersionId) != "ver-new-7x3q" {
		t.Errorf("stage MoveToVersionId = %q, want ver-new-7x3q", aws.ToString(rc.stageIn.MoveToVersionId))
	}
	if aws.ToString(rc.stageIn.RemoveFromVersionId) != oldToken {
		t.Errorf("stage RemoveFromVersionId = %q, want %q", aws.ToString(rc.stageIn.RemoveFromVersionId), oldToken)
	}
}

func TestWriteGroupInvalidParameterConflict(t *testing.T) {
	rc := &recordingClient{}
	rc.stageErr = &types.InvalidParameterException{Message: strPtr("stale")}
	b := newBackend(rc)

	err := b.WriteGroup(context.Background(), "sag-test-sg-team", "old-token", []byte(`{}`), nil)
	if !errors.Is(err, secret.ErrConflict) {
		t.Fatalf("got %v, want ErrConflict", err)
	}
}

func TestWriteGroupInvalidRequestConflict(t *testing.T) {
	rc := &recordingClient{}
	rc.stageErr = &types.InvalidRequestException{Message: strPtr("bad state")}
	b := newBackend(rc)

	err := b.WriteGroup(context.Background(), "sag-test-sg-team", "old-token", []byte(`{}`), nil)
	if !errors.Is(err, secret.ErrConflict) {
		t.Fatalf("got %v, want ErrConflict", err)
	}
}

func TestReadGroupReturnsBlobAndToken(t *testing.T) {
	rc := &recordingClient{}
	rc.getOut = &awssm.GetSecretValueOutput{
		SecretString: aws.String(`{"k":"v"}`),
		VersionId:    aws.String("ver-abc-9z2m"),
	}
	b := newBackend(rc)

	blob, token, err := b.ReadGroup(context.Background(), "sag-test-sg-team")
	if err != nil {
		t.Fatalf("ReadGroup: %v", err)
	}
	if string(blob) != `{"k":"v"}` {
		t.Errorf("blob = %q, want {\"k\":\"v\"}", blob)
	}
	if token != "ver-abc-9z2m" {
		t.Errorf("token = %q, want ver-abc-9z2m", token)
	}
}

func TestReadGroupNotFound(t *testing.T) {
	rc := &recordingClient{}
	rc.getErr = &types.ResourceNotFoundException{Message: strPtr("not found")}
	b := newBackend(rc)

	_, _, err := b.ReadGroup(context.Background(), "sag-test-sg-absent")
	if !errors.Is(err, secret.ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
}

func TestInitGroupCreatesWithEmptyJSON(t *testing.T) {
	rc := &recordingClient{}
	b := newBackend(rc)

	const group = "team"
	labels := map[string]string{"sag.group": group}
	if err := b.InitGroup(context.Background(), "sag-test-sg-team", labels); err != nil {
		t.Fatalf("InitGroup: %v", err)
	}
	if rc.createIn == nil {
		t.Fatal("CreateSecret was not called")
	}
	if aws.ToString(rc.createIn.SecretString) != "{}" {
		t.Errorf("CreateSecret SecretString = %q, want {}", aws.ToString(rc.createIn.SecretString))
	}
	if len(rc.createIn.Tags) != 1 {
		t.Fatalf("got %d tags, want 1", len(rc.createIn.Tags))
	}
	if aws.ToString(rc.createIn.Tags[0].Key) != "sag.group" || aws.ToString(rc.createIn.Tags[0].Value) != group {
		t.Errorf("tag = %q=%q, want sag.group=%s", aws.ToString(rc.createIn.Tags[0].Key), aws.ToString(rc.createIn.Tags[0].Value), group)
	}
}

func TestInitGroupExistsReturnsNil(t *testing.T) {
	rc := &recordingClient{}
	rc.createErr = &types.ResourceExistsException{Message: strPtr("already exists")}
	b := newBackend(rc)

	if err := b.InitGroup(context.Background(), "sag-test-sg-team", nil); err != nil {
		t.Fatalf("InitGroup with existing item: got %v, want nil", err)
	}
}

func TestReadGroupWithARNItem(t *testing.T) {
	const arnItem = "arn:aws:secretsmanager:eu-central-1:123456789012:secret:billing/shared/dsns-AbCdEf"
	rc := &recordingClient{}
	rc.getOut = &awssm.GetSecretValueOutput{
		SecretString: aws.String(`{"billing-db.conn":"v"}`),
		VersionId:    aws.String("ver-arn-1a2b"),
	}
	b := newBackend(rc)

	blob, token, err := b.ReadGroup(context.Background(), arnItem)
	if err != nil {
		t.Fatalf("ReadGroup with ARN: %v", err)
	}
	if string(blob) != `{"billing-db.conn":"v"}` {
		t.Errorf("blob = %q, want expected JSON", blob)
	}
	if token != "ver-arn-1a2b" {
		t.Errorf("token = %q, want ver-arn-1a2b", token)
	}
}

func TestMetadataWithARNItem(t *testing.T) {
	const arnItem = "arn:aws:secretsmanager:eu-central-1:123456789012:secret:billing/shared/dsns-AbCdEf"
	rc := &recordingClient{}
	rc.describeOut = &awssm.DescribeSecretOutput{
		Name: aws.String(arnItem),
		Tags: []types.Tag{
			{Key: aws.String("sag.group"), Value: aws.String("billing")},
		},
	}
	b := newBackend(rc)

	meta, err := b.Metadata(context.Background(), arnItem)
	if err != nil {
		t.Fatalf("Metadata with ARN: %v", err)
	}
	if meta.Name != arnItem {
		t.Errorf("Name = %q, want ARN", meta.Name)
	}
	if meta.Labels["sag.group"] != "billing" {
		t.Errorf("Labels[sag.group] = %q, want billing", meta.Labels["sag.group"])
	}
}
