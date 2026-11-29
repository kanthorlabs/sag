//go:build devxe2e

package dxh

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
)

func removeLocalStackGroupSecrets(ctx context.Context) error {
	if !localStackReachable() {
		return nil
	}
	client := LocalStackClient()
	var nextToken *string
	var errs []string
	for {
		out, err := client.ListSecrets(ctx, &secretsmanager.ListSecretsInput{
			NextToken: nextToken,
		})
		if err != nil {
			var notFound *smtypes.ResourceNotFoundException
			if errors.As(err, &notFound) {
				return nil
			}
			return err
		}
		for _, entry := range out.SecretList {
			name := aws.ToString(entry.Name)
			tagged := false
			for _, tag := range entry.Tags {
				if aws.ToString(tag.Key) == "sag.group" {
					tagged = true
					break
				}
			}
			if !tagged {
				continue
			}
			_, delErr := client.DeleteSecret(ctx, &secretsmanager.DeleteSecretInput{
				SecretId:                   aws.String(name),
				ForceDeleteWithoutRecovery: aws.Bool(true),
			})
			if delErr != nil {
				var nf *smtypes.ResourceNotFoundException
				if !errors.As(delErr, &nf) {
					errs = append(errs, name+": "+delErr.Error())
				}
			}
		}
		if aws.ToString(out.NextToken) == "" {
			break
		}
		nextToken = out.NextToken
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func localStackReachable() bool {
	conn, err := net.DialTimeout("tcp", localStackHostAddr, time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}
