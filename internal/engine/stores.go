package engine

import (
	"cmp"
	"fmt"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/elasticache"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/rds"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/vincentri/slsv/internal/config"
)

// Local credentials for Floci-hosted SQL. Only the local stage runs RDS (ADR 0004), so these
// never protect real data.
const sqlUser, sqlPassword = "slsv", "slsv-local"

// sqlDatabases runs every postgres/mysql database as an RDS instance. That's the local stage
// only: whatever the provider (e.g. neon), the local stage runs on Floci (ADR 0003).
func (d *deployer) sqlDatabases() error {
	for _, name := range sortedKeys(d.app.Databases) {
		db := d.app.Databases[name]
		if db.Type != "postgres" && db.Type != "mysql" {
			continue
		}
		if err := d.localOnly("databases."+name, db.Provider); err != nil {
			return err
		}
		dbName := db.Name
		if dbName == "" {
			dbName = name
		}
		inst, err := rds.NewInstance(d.ctx, name, &rds.InstanceArgs{
			Identifier:        pulumi.String(d.name(name)),
			Engine:            pulumi.String(db.Type),
			DbName:            pulumi.String(dbName),
			Username:          pulumi.String(sqlUser),
			Password:          pulumi.String(sqlPassword),
			InstanceClass:     pulumi.String(cmp.Or(db.AWS.InstanceClass, "db.t3.micro")),
			AllocatedStorage:  pulumi.Int(valueOr(db.AWS.Storage, 20)),
			SkipFinalSnapshot: pulumi.Bool(true),
		}, d.dataOpts()...)
		if err != nil {
			return err
		}
		d.env[config.EnvKey("DATABASE", name)] = pulumi.Sprintf("%s://%s:%s@%s:%d/%s", db.Type, sqlUser, sqlPassword, inst.Address, inst.Port, dbName)
	}
	return nil
}

// caches runs every cache as an ElastiCache replication group (local stage only, as above).
func (d *deployer) caches() error {
	for _, name := range sortedKeys(d.app.Caches) {
		c := d.app.Caches[name]
		if err := d.localOnly("caches."+name, c.Provider); err != nil {
			return err
		}
		rg, err := elasticache.NewReplicationGroup(d.ctx, name, &elasticache.ReplicationGroupArgs{
			ReplicationGroupId: pulumi.String(d.name(name)),
			Description:        pulumi.String(name),
			Engine:             pulumi.String(c.Type),
			NodeType:           pulumi.String(cmp.Or(c.AWS.NodeType, "cache.t3.micro")),
			NumCacheClusters:   pulumi.Int(valueOr(c.AWS.Nodes, 1)),
		}, d.dataOpts()...)
		if err != nil {
			return err
		}
		host := rg.PrimaryEndpointAddress
		if d.stage == "local" {
			// Floci reports localhost; Lambdas reach the Valkey container by its bridge IP.
			container := "floci-aws-valkey-" + d.name(name)
			host = rg.PrimaryEndpointAddress.ApplyT(func(string) (string, error) { return d.in.ContainerIP(container) }).(pulumi.StringOutput)
		}
		d.env[config.EnvKey("REDIS", name)] = pulumi.Sprintf("redis://%s:6379", host)
	}
	return nil
}

// localOnly stops SQL/cache provisioning outside the local stage until SLSV-10 adds the
// Neon and Upstash providers. Lint already rejects AWS-hosted ones there (ADR 0004).
func (d *deployer) localOnly(path, provider string) error {
	if d.stage == "local" {
		return nil
	}
	return fmt.Errorf("%s: provider %q on non-local stages isn't supported yet (SLSV-10)", path, cmp.Or(provider, d.app.Provider))
}
