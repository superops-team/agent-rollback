## Why

`agent-rollback` 的核心承诺是让 AI agent 工作区可以安全、精确地回滚。当前端到端审查发现两个直接影响生产安全的问题：`SelectiveRevert` 使用 newest-first 操作日志寻找“前一个 checkpoint”，会选错 baseline；`RestoreCheckpoint` 在验证对象完整性前先删除当前文件，失败时可能留下半恢复工作区。

这项变更现在需要做，因为回滚工具一旦在生产工作区误删、误恢复或卡死，用户失去的不是单个功能，而是对工具本身的信任和工作区安全边界。

## What Changes

- 修复 selective revert 的前置 checkpoint 选择规则，按时间顺序定位目标操作的真实前置状态。
- 为全量 restore 增加预检，确保 manifest、对象、路径和目标写入条件在破坏性操作前通过验证。
- 定义恢复失败时的安全行为：不允许在已知对象缺失或路径非法时删除/覆盖工作区文件。
- 为 `diff --patch` 定义固定的默认资源边界：单文件最多 1 MiB、最多 20,000 行，且 LCS 工作量估算最多 2,000,000 个单元；超过边界时输出跳过原因，避免生产工作区无界消耗 CPU/内存。
- 补充覆盖核心风险路径的单元、集成和基准测试。

## Capabilities

### New Capabilities

- `rollback-safety`: 覆盖 selective revert 正确性、事务式 restore 预检、失败安全语义和生产性能保护边界。

### Modified Capabilities

<!-- No existing specs yet. This repository is being initialized with its first OpenSpec change. -->

## Impact

- Affected code:
  - `rollback/selective.go`: 修复 `SelectiveRevert` 操作日志顺序和 baseline 选择。
  - `rollback/checkpoint.go`: 为 `RestoreCheckpoint` 增加破坏性操作前的预检和失败安全流程。
  - `rollback/store.go`: 可能增加对象验证、hash 校验或 manifest 校验辅助函数。
  - `rollback/diff.go`: 为 `FileDiff` / `FullPatch` 增加二进制、大文件和大行数保护，同时保持小文本文件 `UnifiedDiff` 行为。
  - `cmd/agent-rollback/main.go`: 保持 `diff --patch` 输出可读，显示被跳过文件的明确原因；不新增 CLI 配置项。
  - `rollback/rollback_test.go` 与 `benchmark/benchmark_test.go`: 增加回归测试和性能 guard 测试。
- APIs:
  - Go library 的现有公开方法名保持兼容。
  - 可以新增错误分类辅助类型或私有 helper，但不得破坏现有调用方编译。
- Dependencies:
  - 不引入新的外部 Go dependency，优先使用标准库。
