package awssm

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	awssm "github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
	"github.com/kanthorlabs/sag/internal/secret"
)

func (b *Backend) ReadGroup(ctx context.Context, item string) ([]byte, string, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()

	out, err := b.client.GetSecretValue(ctx, &awssm.GetSecretValueInput{
		SecretId:     aws.String(item),
		VersionStage: aws.String("AWSCURRENT"),
	})
	if err != nil {
		var notFound *types.ResourceNotFoundException
		if errors.As(err, &notFound) {
			return nil, "", secret.ErrNotFound
		}
		return nil, "", mapErr(err)
	}
	if out.SecretString == nil {
		return nil, "", secret.ErrNotFound
	}
	blob := []byte(*out.SecretString)
	token := aws.ToString(out.VersionId)
	return blob, token, nil
}

func (b *Backend) WriteGroup(ctx context.Context, item, token string, blob []byte, _ map[string]string) error {
	clientToken, err := randomToken()
	if err != nil {
		return err
	}

	putCtx, putCancel := context.WithTimeout(ctx, callTimeout)
	defer putCancel()
	putOut, err := b.client.PutSecretValue(putCtx, &awssm.PutSecretValueInput{
		SecretId:           aws.String(item),
		SecretString:       aws.String(string(blob)),
		ClientRequestToken: aws.String(clientToken),
		VersionStages:      []string{"SAGPENDING"},
	})
	if err != nil {
		return mapErr(err)
	}
	newVersion := aws.ToString(putOut.VersionId)

	stageCtx, stageCancel := context.WithTimeout(ctx, callTimeout)
	defer stageCancel()
	_, stageErr := b.client.UpdateSecretVersionStage(stageCtx, &awssm.UpdateSecretVersionStageInput{
		SecretId:            aws.String(item),
		VersionStage:        aws.String("AWSCURRENT"),
		MoveToVersionId:     aws.String(newVersion),
		RemoveFromVersionId: aws.String(token),
	})
	if stageErr != nil {
		var paramErr *types.InvalidParameterException
		var reqErr *types.InvalidRequestException
		if errors.As(stageErr, &paramErr) || errors.As(stageErr, &reqErr) {
			return secret.ErrConflict
		}
		return mapErr(stageErr)
	}
	return nil
}

func (b *Backend) InitGroup(ctx context.Context, item string, labels map[string]string) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()

	tags := labelsToTags(labels)
	_, err := b.client.CreateSecret(ctx, &awssm.CreateSecretInput{
		Name:         aws.String(item),
		SecretString: aws.String("{}"),
		Tags:         tags,
	})
	if err != nil {
		var exists *types.ResourceExistsException
		if errors.As(err, &exists) {
			return nil
		}
		return mapErr(err)
	}
	return nil
}

func randomToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

var _ secret.GroupStorage = (*Backend)(nil)
