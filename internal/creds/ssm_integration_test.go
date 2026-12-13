//go:build integration

package creds

import (
	"context"
	"net/http"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
)

func TestSSMStoreOnFloci(t *testing.T) {
	if _, err := http.Get("http://localhost:4566"); err != nil {
		t.Skip("Floci not running on :4566")
	}
	s := SSM{Client: ssm.NewFromConfig(aws.Config{Region: "us-east-1",
		Credentials: credentials.NewStaticCredentialsProvider("test", "test", ""), BaseEndpoint: aws.String("http://localhost:4566")})}
	ctx := context.Background()
	name := "/slsv/itcreds/prod/cloudflare-token"
	t.Cleanup(func() { s.Client.DeleteParameter(ctx, &ssm.DeleteParameterInput{Name: &name}) })

	if _, found, err := s.Get(ctx, name); err != nil || found {
		t.Fatalf("missing parameter: found=%v err=%v", found, err)
	}
	for _, v := range []string{"one", "two"} { // second Put overwrites
		if err := s.Put(ctx, name, v); err != nil {
			t.Fatal(err)
		}
		if got, found, err := s.Get(ctx, name); err != nil || !found || got != v {
			t.Fatalf("got %q %v %v, want %s", got, found, err, v)
		}
	}
}
