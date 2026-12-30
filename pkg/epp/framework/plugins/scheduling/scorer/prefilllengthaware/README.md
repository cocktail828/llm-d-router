# prefill-length-aware

## 设计目标

`prefill-length-aware` 根据每个 endpoint 在 prefix-cache 命中后仍需计算的 prefill token 数进行过滤和排序。它适合 P 节点按 prefill 工作量划分不同服务区间的部署。

对每个 endpoint 单独计算待计算长度：

```text
remainingPrefillTokens(endpoint) =
  max(promptTokens - cachedPrefixTokens(endpoint), 0)
```

`cachedPrefixTokens` 来自该 endpoint 的 prefix-cache 命中信息。因此，同一个请求在不同 endpoint 上可以落入不同的长度区间。

## Pod 区间标签

Pod 通过 label 声明自己适配的 prefill token 区间。默认 label key 是 `llm-d.ai/prefill-length-range`。

```yaml
metadata:
  labels:
    llm-d.ai/prefill-length-range: "0-8192"
```

区间是包含边界的闭区间。支持开放边界：

```yaml
# 无下限，实际下限按 0 处理
llm-d.ai/prefill-length-range: "-8192"

# 无上限
llm-d.ai/prefill-length-range: "8193-"
```

区间必须满足以下条件：

- 至少包含一个连字符
- 非空边界必须是非负整数
- 下限不能大于上限
- 同一部署中的区间建议连续且不重叠

缺少 label 或 label 无法解析时，endpoint 使用最高区间作为默认区间。没有任何合法区间时，默认区间为 `0-`。

## 配置

```yaml
plugins:
  - type: prefill-length-aware
    name: prefill-router
    parameters:
      label: llm-d.ai/prefill-length-range
      enableFiltering: true
      allowUpwardEscape: true
```

参数说明：

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `label` | `llm-d.ai/prefill-length-range` | Pod 区间 label key |
| `enableFiltering` | `false` | 是否启用区间硬过滤。关闭时 Filter 原样保留 endpoint，由 Scorer 排序 |
| `allowUpwardEscape` | `false` | 启用过滤且没有区间命中时是否允许选择更高区间 |

## Filter 行为

`enableFiltering` 默认是 `false`。关闭时，Filter 原样返回全部 endpoint，不执行区间淘汰或向上逃逸。Scorer 仍然计算每个 endpoint 的区间分数，调度系统可以继续使用这些分数完成排序。

设置为 `true` 后才执行区间硬过滤。

启用过滤后，Filter 使用 endpoint-specific 的待计算长度判断区间是否命中。

- 命中区间的 endpoint 进入正常候选集合
- 有正常候选时，只返回正常候选
- 没有正常候选且 `allowUpwardEscape=false` 时返回空集合
- 没有正常候选且 `allowUpwardEscape=true` 时选择最近的更高区间
- 不允许向更低区间回退
- 已经处于最高区间时没有可逃逸的更高区间

Pod label 由 endpoint metadata 在每个调度周期读取。label patch 在 discovery 发布新 metadata 后即可生效，不需要重启 EPP。

## Scorer 行为

Scorer 可以与 Filter 同时启用，用于在候选 endpoint 中排序。

- 区间命中分数高于 fallback 分数
- 区间越窄，适配专一性分数越高
- 区间内 headroom 越合适，分数越高
- 更高区间的向上逃逸候选使用较低分数，并按距离当前待计算长度排序
- 低于当前长度的区间不会因为 scorer 得分而触发向下回退

Filter 负责可选的区间硬约束，Scorer 负责候选集合内部的偏好排序，picker 负责最终选择。默认关闭过滤时，Scorer 仍然生效。

## 与 context-length-aware 的区别

`context-length-aware` 默认根据请求 prompt 的输入 token 长度和 Pod 的 context range 路由。`prefill-length-aware` 使用 endpoint-specific 的 prefix-cache 命中后待计算 token 长度，因此同一请求在不同 endpoint 上可能得到不同的路由长度。

`prefill-length-aware` 关注 prefill 计算工作量，不把输出 token cap 自动加入长度。若部署需要按 prompt 加输出上限路由，应单独扩展配置和长度定义。

## 推荐调度配置

```yaml
plugins:
  - type: prefill-length-aware
    name: prefill-router
    parameters:
      label: llm-d.ai/prefill-length-range
      enableFiltering: true
      allowUpwardEscape: true
  - type: max-score-picker

schedulingProfiles:
  - name: default
    plugins:
      - pluginRef: prefill-router
      - pluginRef: max-score-picker
```

建议为每个 P 节点池配置清晰、连续且不重叠的区间，并通过实际 prefill 吞吐和显存容量确定区间边界。
