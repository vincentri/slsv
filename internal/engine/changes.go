package engine

import (
	"fmt"
	"slices"
	"strings"
)

// Change is one resource a deploy would touch.
type Change struct {
	Op   string `json:"op"` // create, update, delete, replace, ...
	Type string `json:"type"`
	Name string `json:"name"`
}

// dataStores hold data a deploy can't recreate.
var dataStores = []string{
	"aws:dynamodb/table:Table", "aws:s3/bucket:Bucket", "aws:rds/instance:Instance",
	"aws:elasticache/replicationGroup:ReplicationGroup", "aws:sqs/queue:Queue",
	"slsv:index:NeonDatabase", "slsv:index:UpstashRedis",
}

// CheckDataLoss refuses changes that would delete or replace a data store, unless allowed.
func CheckDataLoss(changes []Change, allow bool) error {
	var lost []string
	for _, c := range changes {
		site := c.Type == "aws:s3/bucket:Bucket" && strings.HasPrefix(c.Name, "site-") // rebuilt from source on every deploy
		if slices.Contains(dataStores, c.Type) && !site && (c.Op == "delete" || strings.Contains(c.Op, "replace")) {
			lost = append(lost, fmt.Sprintf("%s %s (%s)", c.Op, c.Name, c.Type))
		}
	}
	if allow || len(lost) == 0 {
		return nil
	}
	return fmt.Errorf("this would destroy data:\n  %s\nre-run with --allow-delete if that's intended", strings.Join(lost, "\n  "))
}
