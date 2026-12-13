package engine

import (
	"encoding/json"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/cloudwatch"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/lambda"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/secretsmanager"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/vincentri/slsv/internal/config"
)

// eventTriggers wires `schedule:`, `on:` and `aws.eventPattern` to EventBridge rules on the
// default bus, where the SDK's emit() publishes.
func (d *deployer) eventTriggers(fns map[string]*lambda.Function) error {
	for _, name := range sortedKeys(d.app.Functions) {
		fn := d.app.Functions[name]
		if fn.Schedule != "" {
			if err := d.rule(name+"-schedule", fns[name], &cloudwatch.EventRuleArgs{
				Name: pulumi.String(d.name(name + "-schedule")), ScheduleExpression: pulumi.String(fn.Schedule),
			}); err != nil {
				return err
			}
		}
		var pattern any
		switch {
		case fn.On != "":
			// Any app may publish it, but only from this stage: emit() sets source to <app>.<stage>.
			// ponytail: also matches the bare app name, what SDKs before 0.2.8 send (those leak
			// across stages of this app); drop once no app runs an older SDK.
			pattern = map[string]any{"detail-type": []string{fn.On},
				"source": []any{map[string]string{"suffix": "." + d.stage}, d.app.Name}}
		case fn.AWS.EventPattern != nil:
			pattern = fn.AWS.EventPattern
		}
		if pattern != nil {
			b, err := json.Marshal(pattern)
			if err != nil {
				return err
			}
			if err := d.rule(name+"-on", fns[name], &cloudwatch.EventRuleArgs{
				Name: pulumi.String(d.name(name + "-on")), EventPattern: pulumi.String(string(b)),
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *deployer) rule(id string, fn *lambda.Function, args *cloudwatch.EventRuleArgs) error {
	rule, err := cloudwatch.NewEventRule(d.ctx, id, args, d.opts...)
	if err != nil {
		return err
	}
	if _, err := lambda.NewPermission(d.ctx, id, &lambda.PermissionArgs{
		Action: pulumi.String("lambda:InvokeFunction"), Function: fn.Name,
		Principal: pulumi.String("events.amazonaws.com"), SourceArn: rule.Arn,
	}, d.opts...); err != nil {
		return err
	}
	_, err = cloudwatch.NewEventTarget(d.ctx, id, &cloudwatch.EventTargetArgs{Rule: rule.Name, Arn: fn.Arn}, d.opts...)
	return err
}

// secrets stores each declared secret's value in Secrets Manager. Functions get
// SECRET_<NAME> = the secret's id, never the value; the SDK fetches it at runtime.
func (d *deployer) secrets() error {
	for _, name := range d.app.Secrets {
		s, err := secretsmanager.NewSecret(d.ctx, name, &secretsmanager.SecretArgs{
			Name: pulumi.String(d.name(name)), RecoveryWindowInDays: pulumi.Int(0),
		}, d.opts...)
		if err != nil {
			return err
		}
		d.grants.secrets = append(d.grants.secrets, s.Arn)
		if _, err := secretsmanager.NewSecretVersion(d.ctx, name, &secretsmanager.SecretVersionArgs{
			SecretId: s.ID(), SecretString: pulumi.ToSecret(pulumi.String(d.in.Secrets[name])).(pulumi.StringOutput),
		}, d.opts...); err != nil {
			return err
		}
		d.env[config.EnvKey("SECRET", name)] = s.Name
	}
	return nil
}
