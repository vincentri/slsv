package engine

import (
	"strings"
	"testing"
)

func TestDataLossNeedsAllowDelete(t *testing.T) {
	changes := []Change{
		{Op: "create", Type: "aws:dynamodb/table:Table", Name: "new"},
		{Op: "update", Type: "aws:dynamodb/table:Table", Name: "edited"},
		{Op: "delete", Type: "aws:lambda/function:Function", Name: "oldfn"},
		{Op: "delete", Type: "aws:dynamodb/table:Table", Name: "orders"},
		{Op: "replace", Type: "aws:s3/bucket:Bucket", Name: "uploads"},
		{Op: "delete", Type: "aws:rds/instance:Instance", Name: "main"},
		{Op: "delete", Type: "aws:sqs/queue:Queue", Name: "jobs"},
	}
	err := CheckDataLoss(changes, false)
	if err == nil {
		t.Fatal("expected data loss to be refused")
	}
	for _, want := range []string{"orders", "uploads", "main", "jobs", "--allow-delete"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should mention %s: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "oldfn") || strings.Contains(err.Error(), "edited") {
		t.Errorf("only data stores losing data: %v", err)
	}
	if CheckDataLoss(changes, true) != nil {
		t.Error("--allow-delete must let it through")
	}
	if CheckDataLoss(changes[:3], false) != nil {
		t.Error("no data loss, no error")
	}
}

func TestSiteBucketsAreNotData(t *testing.T) {
	if err := CheckDataLoss([]Change{{Op: "delete", Type: "aws:s3/bucket:Bucket", Name: "site-web"}}, false); err != nil {
		t.Errorf("site buckets are rebuilt from source: %v", err)
	}
}

func TestNeonAndUpstashAreData(t *testing.T) {
	for _, typ := range []string{"slsv:index:NeonDatabase", "slsv:index:UpstashRedis"} {
		if err := CheckDataLoss([]Change{{Op: "delete", Type: typ, Name: "x"}}, false); err == nil {
			t.Errorf("%s holds data", typ)
		}
	}
}
