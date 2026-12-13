---
"@slsv/sdk": patch
---

`emit()` now sets the event source to `<app>.<stage>`, so stages of one app in the same AWS account no longer receive each other's events (SLSV-21). Needs slsv CLI 0.3.0+.
