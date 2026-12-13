package config

import "testing"

const staged = `
app: shop
provider: aws
functions:
  api:
    handler: src/api.handler
    runtime: node22
    timeout: 10
    schedule: "rate(1 hour)"
    http: [{ method: GET, path: /a }]
stages:
  prod:
    aws: { profile: shop-prod }
    functions:
      api:
        timeout: 60
        schedule: null
        http: [{ method: GET, path: /b }]
`

func TestStageOverlayMergesOverTheBase(t *testing.T) {
	app, problems := ParseStage([]byte(staged), "prod")
	if len(problems) != 0 {
		t.Fatalf("%+v", problems)
	}
	fn := app.Functions["api"]
	if *fn.Timeout != 60 || fn.Schedule != "" || len(fn.HTTP) != 1 || fn.HTTP[0].Path != "/b" || fn.Handler != "src/api.handler" {
		t.Fatalf("merged function wrong: %+v", fn)
	}
	if app.AWS.Profile != "shop-prod" {
		t.Fatalf("aws profile not applied: %+v", app.AWS)
	}
	dev, _ := ParseStage([]byte(staged), "dev")
	if *dev.Functions["api"].Timeout != 10 || dev.AWS.Profile != "" {
		t.Fatalf("dev must keep the base: %+v", dev)
	}
}

func TestTyposInAnyStageOverlayAreReported(t *testing.T) {
	_, problems := ParseStage([]byte(`
app: shop
provider: aws
stages:
  prod:
    functions:
      api: { timout: 60 }
`), "dev")
	assertProblem(t, problems, "stages.prod.functions.api.timout", "unknown field")
}

func TestAppliedStageTypoIsReportedOnceWhereItIsWritten(t *testing.T) {
	_, problems := ParseStage([]byte(`
app: shop
provider: aws
stages:
  prod:
    tagz: {}
`), "prod")
	if len(problems) != 1 || problems[0].Path != "stages.prod.tagz" {
		t.Fatalf("got %+v", problems)
	}
}
