package engine

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/cloudwatch"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ec2"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ecr"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ecs"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/vincentri/slsv/internal/config"
)

// flociRegistry is where Floci serves ECR images on the host.
const flociRegistry = "localhost:5100"

// workerContainer is the one container in every worker task.
const workerContainer = "app"

// pushMu serializes image pushes.
var pushMu sync.Mutex

// RegistryLogin is how docker logs in to push a worker image.
type RegistryLogin struct{ Registry, User, Password string }

// workerSpec is WORKER_<NAME>: what the SDK's worker('name').run() needs to call RunTask.
type workerSpec struct {
	Cluster        string   `json:"cluster"`
	TaskDefinition string   `json:"taskDefinition"`
	Container      string   `json:"container"`
	Subnets        []string `json:"subnets,omitempty"`
	SecurityGroups []string `json:"securityGroups,omitempty"`
	AssignPublicIP *bool    `json:"assignPublicIp,omitempty"`
}

// workers creates a Fargate task definition per worker, with its image pushed to its own ECR
// repository, and adds WORKER_<NAME> to the env contract. Nothing runs until a function calls
// worker('name').run(): one task per call.
func (d *deployer) workers() error {
	if len(d.app.Workers) == 0 {
		return nil
	}
	cluster, err := ecs.NewCluster(d.ctx, "workers", &ecs.ClusterArgs{Name: pulumi.String(d.name("workers"))}, d.opts...)
	if err != nil {
		return err
	}
	role, err := iam.NewRole(d.ctx, "workers", &iam.RoleArgs{
		Name:             pulumi.String(d.name("workers")),
		AssumeRolePolicy: pulumi.String(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ecs-tasks.amazonaws.com"},"Action":"sts:AssumeRole"}]}`),
	}, d.opts...)
	if err != nil {
		return err
	}
	// One role is both the execution role (pull the image, write logs) and the task role (data).
	if _, err := iam.NewRolePolicyAttachment(d.ctx, "workers-execution", &iam.RolePolicyAttachmentArgs{
		Role: role.Name, PolicyArn: pulumi.String("arn:aws:iam::aws:policy/service-role/AmazonECSTaskExecutionRolePolicy"),
	}, d.opts...); err != nil {
		return err
	}
	if err := d.dataPolicy("workers-data", role, false); err != nil {
		return err
	}
	d.grants.workerRoles = append(d.grants.workerRoles, role.Arn)

	login := ecr.GetAuthorizationTokenOutput(d.ctx, ecr.GetAuthorizationTokenOutputArgs{}, d.invoke...)
	registry := login.ProxyEndpoint().ApplyT(func(e string) string {
		if d.stage == "local" {
			// Floci's ECR endpoints name a host docker can't resolve; its backing registry is
			// published on localhost:5100, and Floci runs tasks from there too.
			return flociRegistry
		}
		return strings.TrimPrefix(strings.TrimPrefix(e, "https://"), "http://")
	}).(pulumi.StringOutput)
	network, err := d.workerNetwork()
	if err != nil {
		return err
	}
	for _, name := range sortedKeys(d.app.Workers) {
		w := d.app.Workers[name]
		repo, err := ecr.NewRepository(d.ctx, name, &ecr.RepositoryArgs{Name: pulumi.String(d.name(name)), ForceDelete: pulumi.Bool(true)}, d.opts...)
		if err != nil {
			return err
		}
		if d.stage != "local" { // Floci's ECR has no lifecycle policy API
			if _, err := ecr.NewLifecyclePolicy(d.ctx, name, &ecr.LifecyclePolicyArgs{Repository: repo.Name,
				Policy: pulumi.String(`{"rules":[{"rulePriority":1,"description":"keep the last 10 images","selection":{"tagStatus":"any","countType":"imageCountMoreThan","countNumber":10},"action":{"type":"expire"}}]}`),
			}, d.opts...); err != nil {
				return err
			}
		}
		image := d.in.WorkerImages[name]
		tag := strings.TrimPrefix(image, "sha256:")
		tag = tag[:min(len(tag), 12)] // same build, same tag: an unchanged image pushes nothing
		ref := pulumi.All(registry, repo.Name, login.UserName(), login.Password()).ApplyT(func(v []any) (string, error) {
			ref := fmt.Sprintf("%s/%s:%s", v[0], v[1], tag)
			if d.in.Push == nil || d.ctx.DryRun() { // previews never push
				return ref, nil
			}
			pushMu.Lock() // pushes run in parallel applies; docker login rewrites ~/.docker/config.json
			defer pushMu.Unlock()
			return ref, d.in.Push(image, ref, RegistryLogin{v[0].(string), v[2].(string), v[3].(string)})
		}).(pulumi.StringOutput)

		logGroup := "/aws/ecs/" + d.name(name)
		if _, err := cloudwatch.NewLogGroup(d.ctx, "worker:"+name, &cloudwatch.LogGroupArgs{
			Name: pulumi.String(logGroup), RetentionInDays: pulumi.Int(valueOr(d.app.LogRetentionDays, 14)),
		}, d.opts...); err != nil {
			return err
		}
		cpu, memory := w.Size()
		arch := cmp.Or(w.AWS.Architecture, "arm64")
		containers := pulumi.All(ref, d.workerEnv(w).ToStringMapOutput()).ApplyT(func(v []any) (string, error) {
			env := []map[string]string{}
			vars := v[1].(map[string]string)
			for _, k := range sortedKeys(vars) {
				env = append(env, map[string]string{"name": k, "value": vars[k]})
			}
			def := map[string]any{"name": workerContainer, "image": v[0], "essential": true, "environment": env}
			if d.stage != "local" { // Floci's awslogs driver is a no-op
				def["logConfiguration"] = map[string]any{"logDriver": "awslogs", "options": map[string]string{
					"awslogs-group": logGroup, "awslogs-region": d.in.Region, "awslogs-stream-prefix": workerContainer}}
			}
			b, err := json.Marshal([]any{def})
			return string(b), err
		}).(pulumi.StringOutput)
		args := &ecs.TaskDefinitionArgs{
			Family: pulumi.String(d.name(name)), RequiresCompatibilities: pulumi.ToStringArray([]string{"FARGATE"}),
			NetworkMode: pulumi.String("awsvpc"), Cpu: pulumi.String(fmt.Sprint(cpu)), Memory: pulumi.String(fmt.Sprint(memory)),
			RuntimePlatform: &ecs.TaskDefinitionRuntimePlatformArgs{
				OperatingSystemFamily: pulumi.String("LINUX"), CpuArchitecture: pulumi.String(map[string]string{"arm64": "ARM64", "x86_64": "X86_64"}[arch]),
			},
			ExecutionRoleArn: role.Arn, TaskRoleArn: role.Arn, ContainerDefinitions: containers,
		}
		if w.AWS.EphemeralStorage != nil {
			args.EphemeralStorage = &ecs.TaskDefinitionEphemeralStorageArgs{SizeInGib: pulumi.Int(*w.AWS.EphemeralStorage)}
		}
		td, err := ecs.NewTaskDefinition(d.ctx, name, args, d.opts...)
		if err != nil {
			return err
		}
		d.grants.taskDefinitions = append(d.grants.taskDefinitions, pulumi.Sprintf("arn:aws:ecs:*:*:task-definition/%s:*", td.Family))

		spec := pulumi.All(cluster.Name, td.Family, network.subnets, network.securityGroups).ApplyT(func(v []any) (string, error) {
			s := workerSpec{Cluster: v[0].(string), TaskDefinition: v[1].(string), Container: workerContainer,
				Subnets: v[2].([]string), SecurityGroups: v[3].([]string), AssignPublicIP: network.publicIP}
			if w.AWS.VPC != nil && d.stage != "local" { // Floci has only its default VPC
				s.Subnets, s.SecurityGroups = w.AWS.VPC.Subnets, w.AWS.VPC.SecurityGroups
				s.AssignPublicIP = w.AWS.VPC.AssignPublicIP
			}
			b, err := json.Marshal(s)
			return string(b), err
		}).(pulumi.StringOutput)
		d.env[config.EnvKey("WORKER", name)] = spec
	}
	return nil
}

// workerEnv is a worker's container env: its own env:, then the env contract (slsv bindings
// win), then SLSV_MAX_RUNTIME, the deadline the worker must enforce itself.
func (d *deployer) workerEnv(w config.Worker) pulumi.StringMap {
	env := pulumi.StringMap{}
	for k, v := range w.Env {
		env[k] = pulumi.String(v)
	}
	for k, v := range d.env {
		env[k] = v
	}
	env["SLSV_MAX_RUNTIME"] = pulumi.String(fmt.Sprint(valueOr(w.MaxRuntime, 3600)))
	return env
}

type workerNet struct {
	subnets, securityGroups pulumi.StringArrayOutput
	publicIP                *bool
}

// workerNetwork is where tasks of workers without aws.vpc run: the default VPC's public
// subnets, with an egress-only security group and a public IP (to pull images and reach AWS
// APIs without a NAT). Floci has a default VPC too and requires (but ignores) the same setup.
// ponytail: default VPC only; accounts without one must set aws.vpc on each worker.
func (d *deployer) workerNetwork() (workerNet, error) {
	none := pulumi.StringArray{}.ToStringArrayOutput()
	needsDefault := d.stage == "local"
	for _, w := range d.app.Workers {
		needsDefault = needsDefault || w.AWS.VPC == nil
	}
	if !needsDefault {
		return workerNet{subnets: none, securityGroups: none}, nil
	}
	vpc := ec2.LookupVpcOutput(d.ctx, ec2.LookupVpcOutputArgs{Default: pulumi.Bool(true)}, d.invoke...)
	subnets := ec2.GetSubnetsOutput(d.ctx, ec2.GetSubnetsOutputArgs{Filters: ec2.GetSubnetsFilterArray{
		ec2.GetSubnetsFilterArgs{Name: pulumi.String("default-for-az"), Values: pulumi.ToStringArray([]string{"true"})},
	}}, d.invoke...)
	sg, err := ec2.NewSecurityGroup(d.ctx, "workers", &ec2.SecurityGroupArgs{
		Name: pulumi.String(d.name("workers")), Description: pulumi.String("slsv workers: outbound only"), VpcId: vpc.Id(),
		Egress: ec2.SecurityGroupEgressArray{ec2.SecurityGroupEgressArgs{
			Protocol: pulumi.String("-1"), FromPort: pulumi.Int(0), ToPort: pulumi.Int(0), CidrBlocks: pulumi.ToStringArray([]string{"0.0.0.0/0"}),
		}},
	}, d.opts...)
	if err != nil {
		return workerNet{}, err
	}
	public := true
	return workerNet{subnets: subnets.Ids(), securityGroups: pulumi.StringArray{sg.ID().ToStringOutput()}.ToStringArrayOutput(), publicIP: &public}, nil
}
