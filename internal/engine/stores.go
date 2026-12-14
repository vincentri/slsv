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
		dbName := db.Name
		if dbName == "" {
			dbName = name
		}
		if d.stage != "local" {
			if err := d.neon(name, dbName, db.Provider); err != nil {
				return err
			}
			continue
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
		if d.stage != "local" {
			if err := d.upstash(name, c.Provider); err != nil {
				return err
			}
			continue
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

// hostedURL is a database or cache slsv's own provider plugin runs (internal/plugin).
type hostedURL struct {
	pulumi.CustomResourceState
	URL pulumi.StringOutput `pulumi:"url"`
}

// neon runs a postgres database on Neon: the app's project, a branch per stage and database.
func (d *deployer) neon(name, dbName, provider string) error {
	if p := cmp.Or(provider, d.app.Provider); p != "neon" {
		return fmt.Errorf("databases.%s: provider %q can't host it on stage %s", name, p, d.stage) // lint explains
	}
	var r hostedURL
	err := d.ctx.RegisterResource("slsv:index:NeonDatabase", name, pulumi.Map{
		"project": pulumi.String("slsv-" + d.app.Name), "branch": pulumi.String(d.stage + "-" + name),
		"database": pulumi.String(dbName), "region": pulumi.String(d.in.Region),
	}, &r, append(d.dataOpts(), pulumi.AdditionalSecretOutputs([]string{"url"}))...)
	d.env[config.EnvKey("DATABASE", name)] = r.URL
	d.ctx.Export("database:"+name, r.URL) // migrations connect with it (secret in state)
	return err
}

// upstash runs a cache as an Upstash Redis database in the app's region.
func (d *deployer) upstash(name, provider string) error {
	if p := cmp.Or(provider, d.app.Provider); p != "upstash" {
		return fmt.Errorf("caches.%s: provider %q can't host it on stage %s", name, p, d.stage)
	}
	var r hostedURL
	err := d.ctx.RegisterResource("slsv:index:UpstashRedis", name, pulumi.Map{
		"name": pulumi.String(d.name(name)), "region": pulumi.String(d.in.Region),
	}, &r, append(d.dataOpts(), pulumi.AdditionalSecretOutputs([]string{"url"}))...)
	d.env[config.EnvKey("REDIS", name)] = r.URL
	return err
}
