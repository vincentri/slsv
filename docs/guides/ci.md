# CI and preview stages

`slsv init` writes two GitHub Actions workflows:

| Workflow | When | What |
|---|---|---|
| `.github/workflows/deploy.yml` | push to `main` | `slsv deploy --stage prod` |
| `.github/workflows/preview.yml` | pull request opened/updated | `slsv deploy --stage pr-<number>` |
| | pull request closed | `slsv destroy --stage pr-<number> --allow-delete` |

They reach AWS through **GitHub OIDC**: GitHub hands the job a short-lived token, AWS trades it
for a role's credentials. No access keys are stored anywhere.

## One-time AWS setup

1. **Add GitHub as an identity provider** (once per AWS account): IAM → Identity providers →
   Add provider → OpenID Connect, URL `https://token.actions.githubusercontent.com`, audience
   `sts.amazonaws.com`.

2. **Create a role for CI** with this trust policy (replace `ACCOUNT`, `OWNER/REPO`):

    ```json
    {
      "Version": "2012-10-17",
      "Statement": [{
        "Effect": "Allow",
        "Principal": { "Federated": "arn:aws:iam::ACCOUNT:oidc-provider/token.actions.githubusercontent.com" },
        "Action": "sts:AssumeRoleWithWebIdentity",
        "Condition": {
          "StringEquals": { "token.actions.githubusercontent.com:aud": "sts.amazonaws.com" },
          "StringLike": { "token.actions.githubusercontent.com:sub": "repo:OWNER/REPO:*" }
        }
      }]
    }
    ```

3. **Give it permissions.** slsv creates functions, APIs, queues, tables, buckets, roles and its
   state bucket, so the role needs broad rights in that account. The simple version: attach
   `PowerUserAccess`, plus this inline policy so it can manage the app's IAM roles:

    ```json
    {
      "Version": "2012-10-17",
      "Statement": [{
        "Effect": "Allow",
        "Action": ["iam:*Role*", "iam:PassRole"],
        "Resource": "arn:aws:iam::ACCOUNT:role/APP-*"
      }]
    }
    ```

4. **Tell the workflows**: in the GitHub repo → Settings → Secrets and variables → Actions →
   Variables, add `AWS_ROLE_ARN` (the role's ARN) and, if not `us-east-1`, `AWS_REGION`.

## Keeping prod to CI only

Give developers credentials for a **staging** account (or role) only, and let only the `main`
branch reach prod: create a separate prod role whose trust policy requires the `prod`
environment the deploy workflow uses:

```json
"StringEquals": {
  "token.actions.githubusercontent.com:aud": "sts.amazonaws.com",
  "token.actions.githubusercontent.com:sub": "repo:OWNER/REPO:environment:prod"
}
```

Point the deploy workflow's `AWS_ROLE_ARN` at the prod role (an environment variable on the
`prod` environment) and the preview workflow's at a staging role. Separate AWS accounts for
staging and prod are the stronger version of the same idea.

## Secrets

Values for `secrets:` in `slsv.yml` come from the environment first, so add each as a GitHub
secret and map it in the workflow's `env:` (the template has a commented example).
`CLOUDFLARE_API_TOKEN` is already mapped for custom domains.

## Previews and data

Each `pr-<n>` stage is a full copy of the app with its own empty tables, buckets and queues.
Closing the PR destroys all of it (`--allow-delete`), state included.
