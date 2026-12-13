# Workers (Fargate)

Container jobs for work a Lambda can't do: longer than 15 minutes, more than 10 GB of memory, or needing a real OS toolchain (ffmpeg, torch, ImageMagick). One Fargate task runs per call. There is no pool and no idle timeout, so nothing bills between jobs.

```yaml
workers:
  clipper:
    image: ./worker              # folder with a Dockerfile
    cpu: 2048                    # 256 | 512 | 1024 | 2048 | 4096 | 8192 | 16384 (default 1024)
    memory: 4096                 # MB, within the grid Fargate allows for that cpu (default: its minimum)
    maxRuntime: 1800             # seconds (default 3600), passed as SLSV_MAX_RUNTIME
    env: { HF_HOME: /models }
    aws:
      architecture: arm64        # arm64 (default) | x86_64, must match the Dockerfile
      ephemeralStorage: 100      # GB of disk, 21-200 (default 20)
```

## Starting a job

Workers have no trigger. Start one from handler code:

```ts
import { worker } from "@slsv/sdk";

const { jobId } = await worker("clipper").run({ videoId: "v1" });   // returns at once
```

`run()` calls ECS `RunTask`. The payload arrives in the container as `SLSV_PAYLOAD` (JSON). ECS caps task overrides near 8 KB, so pass an id and let the worker fetch the rest.

Nothing retries a failed job or reports completion. Track state yourself (a row in a table) and poll it; put a queue in front if you need retries. Fargate has no timeout of its own: the worker must read `SLSV_MAX_RUNTIME` and stop itself.

## What slsv creates

Per stage: an ECS cluster `<app>-<stage>-workers` and one role for all workers, with the ECS task execution policy plus the same data grants functions get ([IAM](../architecture/iam.md)). Per worker: an ECR repository `<app>-<stage>-<name>` (keeping the last 10 images), a task definition and a log group `/aws/ecs/<app>-<stage>-<name>`.

Functions get `WORKER_<NAME>`, a JSON spec of the cluster, task definition and network, plus permission to run those task definitions. The container gets its own `env:`, then the same resource variables functions get (slsv's win on a clash), then `SLSV_MAX_RUNTIME`.

On deploy, slsv runs `docker build` for each worker and pushes the image to ECR, tagged by its image id, so an unchanged image pushes nothing. Docker is required for `deploy` as well as `dev`.

## Networking

By default tasks run in the account's default VPC, in its default subnets, with a public IP and an outbound-only security group, so they can pull images and call AWS without a NAT gateway. An account without a default VPC must set `aws.vpc` on every worker:

```yaml
workers:
  clipper:
    image: ./worker
    aws:
      vpc:
        subnets: [subnet-abc]
        securityGroups: [sg-123]
        assignPublicIp: true
```

## Local stage

`slsv dev` builds the image for your machine's architecture, pushes it to Floci's registry (`localhost:5100`), and Floci runs tasks as Docker containers. `aws.vpc` is ignored locally. Editing a file under a worker's `image` folder triggers a full redeploy (rebuild and push), not a hot swap.

Worker logs go to CloudWatch on cloud stages; `slsv logs` streams function logs only.
