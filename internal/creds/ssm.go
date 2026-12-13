package creds

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

// SSM stores tokens as SecureStrings, so IAM decides who on the team can read them.
type SSM struct{ Client *ssm.Client }

func (s SSM) Get(ctx context.Context, name string) (string, bool, error) {
	out, err := s.Client.GetParameter(ctx, &ssm.GetParameterInput{Name: &name, WithDecryption: aws.Bool(true)})
	if _, missing := errors.AsType[*types.ParameterNotFound](err); missing {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return aws.ToString(out.Parameter.Value), true, nil
}

func (s SSM) Put(ctx context.Context, name, value string) error {
	_, err := s.Client.PutParameter(ctx, &ssm.PutParameterInput{Name: &name, Value: &value,
		Type: types.ParameterTypeSecureString, Overwrite: aws.Bool(true), Description: aws.String("slsv provider token")})
	return err
}
