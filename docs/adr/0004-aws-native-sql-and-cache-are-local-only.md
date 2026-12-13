# AWS-native Postgres, MySQL and Redis/Valkey are rejected on non-local stages

slsv's Lambdas run outside a VPC, and slsv creates RDS instances and ElastiCache clusters without VPC networking. On real AWS, ElastiCache is reachable only from inside its VPC, and RDS sits behind a default security group that only admits its own members, so functions cannot connect. Wiring Lambdas into a VPC needs a NAT gateway (~$32/month per AZ) for outbound access, which goes against slsv's low-idle-cost aim. Lint therefore rejects `postgres`, `mysql`, `redis` and `valkey` resources with `provider: aws` on any non-local stage and points to Neon, Upstash, or a bring-your-own connection string via `secrets:`. They still work on the `local` stage.

## Consequences

- MySQL has no managed provider yet, so on non-local stages it is bring-your-own URL only.
- Revisit if users need data stores inside their own AWS network: that would mean adding VPC + NAT wiring as an explicit opt-in.
