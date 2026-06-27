# CodexRadar 降智雷达数据解读

## 数据快照

- 抓取时间：2026-06-27 19:55:23 +0800 CST
- JSON 快照时间：`2026-06-27T19:54:31.109047+08:00`
- 模型 IQ 批次：`2026-06-27-pm`
- 主要来源：[current.json](https://codexradar.com/current.json)、[Codex 雷达页面](https://codexradar.com/)
- 适用范围：本文只解释 CodexRadar 页面里的“降智雷达”、固定 DeepSWE 任务集、多模型对比和额度校准数据，不把页面上的社区评分或 reset 预测当成模型能力结论。

## 结论摘要

1. 当前批次质量最强的是 `GPT-5.5 high`：10/12 通过，IQ 125.0，且成本和 token 消耗明显低于 `GPT-5.5 xhigh`。在这组任务上，`xhigh` 并没有带来更高通过率，反而更贵、更慢。
2. 当前批次效率最强的是 `GPT-5.4 high`：8/12 通过、IQ 100.0、费用约 $15.5，是表内最低成本；但它只有 2 个近期样本，稳定性证据比 5.5 系列弱。
3. `GPT-5.5 medium` 是更均衡的选择：8/12 通过、IQ 100.0、Agent steps 最少、耗时最短、总 tokens 最低。它适合关注速度和成本的常规任务，但本批次漏掉了 1 道历史高通过率题。
4. `Opus 4.8 high` 只是页面参考列：7/12、IQ 87.5、费用 $58.5、总 tokens 57.7M。页面明确标注它是 `CC Max 20x` 的不定期参考列，只进入当天表格，不进入趋势图。
5. IQ 分数基本可由通过数线性推导：12 题满分对应 150 分，每通过 1 题约 12.5 分。因此 10/12 是 125.0，8/12 是 100.0，7/12 是 87.5。这里的 IQ 是站点自定义指数，不是通用智商概念。

## 指标口径

| 指标 | 含义 | 使用注意 |
| --- | --- | --- |
| 通过数 | 固定 12 题中通过的任务数 | 最直接的能力指标；任务数量少，单题权重很高 |
| IQ | 站点把通过数映射成的指数 | 适合看相对变化，不应外推成通用能力分 |
| Agent steps | 完成该批任务消耗的代理动作数 | 越少通常表示执行更直接，但不能单独代表质量 |
| 费用 | 本批任务等价 API 费用 | 受模型定价、cache、输出长度和重试影响 |
| cache 命中率 | cached input tokens / input tokens | 高命中可显著降低实际成本；不同模型之间仍需看通过率 |
| 耗时 | 页面表格展示的任务耗时汇总 | 与 `current.json` 的 `wall_seconds` 字段不是同一口径 |
| 总 tokens | input + output 的总 token 量 | 可辅助判断上下文消耗和成本压力 |

`current.json` 能稳定提供通过数、IQ、费用、tokens、cache tokens、近几天趋势和额度校准；页面 HTML 额外展示了 `Agent steps`、页面口径耗时、`Opus 4.8 high` 参考列和固定任务集的逐题结果。

## 本批次多模型对比

| 配置 | 通过数 | IQ | Agent steps | 费用 | cache 命中率 | 页面耗时 | 总 tokens | 单题通过成本 | 判断 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | --- |
| GPT-5.5 xhigh | 7/12 | 87.5 | 495 | $41.4 | 95.5% | 3.1h | 43.2M | $5.91 | 高成本但当前通过率偏低 |
| GPT-5.5 high | 10/12 | 125.0 | 402 | $26.6 | 93.9% | 1.8h | 25.3M | $2.66 | 当前质量第一，成本也可接受 |
| GPT-5.5 medium | 8/12 | 100.0 | 363 | $20.6 | 94.3% | 1.5h | 20.7M | $2.57 | 速度和 token 效率最好 |
| GPT-5.4 xhigh | 8/12 | 100.0 | 542 | $22.4 | 95.5% | 4.1h | 43.8M | $2.80 | 质量达标但步骤和耗时偏高 |
| GPT-5.4 high | 8/12 | 100.0 | 432 | $15.5 | 95.3% | 2.6h | 29.8M | $1.94 | 当前最便宜，但样本较少 |
| Opus 4.8 high | 7/12 | 87.5 | 611 | $58.5 | 97.6% | 2.9h | 57.7M | $8.36 | 参考列，成本和 token 压力最大 |

关键读法：

- `GPT-5.5 high` 比 `GPT-5.5 xhigh` 多过 3 题，同时少花约 $14.8、少 17.9M tokens、少 93 个 Agent steps。这说明当前任务集上 reasoning effort 不是越高越好。
- `GPT-5.5 medium` 比 `GPT-5.5 high` 少过 2 题，但少花约 $6.0，少 4.6M tokens，步骤也更少。若目标是批量常规开发任务，medium 的性价比值得关注；若目标是一次性攻坚，high 更稳。
- `GPT-5.4 high` 的成本优势明显，但只有 6月27日上午和下午两个样本，不能直接视为稳定领先。
- `Opus 4.8 high` 的 cache 命中率最高，但总 tokens 和费用最高，通过数没有优势。它更适合作为横向参考，不适合作为当前趋势判断主线。

## 固定评测任务集

站点说明这组 IQ 点每天固定使用 12 道混合语言 DeepSWE 任务。语言分布如下：

| 语言 | 任务数 | 覆盖主题 |
| --- | ---: | --- |
| Go | 3 | JSONPath API、语法冲突分析、模块加载与缓存/脚本参数 |
| Python | 3 | HTTP multipart 解析、Bandit 增量缓存、IPython 会话录制回放 |
| TypeScript | 3 | per-origin circuit breaker、链接格式转换、Kea signal selector |
| JavaScript | 1 | CSS shorthand 展开与压缩 |
| Rust | 2 | fd 多 key 排序、SVG 结构选择器保留 |

逐题结果矩阵如下，`P` 表示通过，`F` 表示未过。历史通过率来自页面显示的累计结果。

| # | 任务标识 | 语言 | 历史通过率 | 5.5-xhigh | 5.5-high | 5.5-medium | 5.4-xhigh | 5.4-high |
| ---: | --- | --- | ---: | --- | --- | --- | --- | --- |
| 1 | `ytt-jsonpath-query-api` | Go | 83% | P | P | P | P | P |
| 2 | `participle-grammar-conflict-analysis` | Go | 18% | F | P | F | P | P |
| 3 | `abs-module-cache-flags` | Go | 91% | P | P | P | P | P |
| 4 | `httpx-multipart-response-parsing` | Python | 95% | P | P | F | P | P |
| 5 | `bandit-incremental-cache-control` | Python | 36% | F | P | F | P | F |
| 6 | `ipython-session-bundle-replay` | Python | 22% | F | F | P | F | F |
| 7 | `ofetch-per-origin-circuit-breaker` | TypeScript | 96% | P | P | P | P | P |
| 8 | `obsidian-linter-link-format-conversion` | TypeScript | 15% | F | P | P | F | F |
| 9 | `kea-atomic-signal-selectors` | TypeScript | 63% | P | F | P | P | P |
| 10 | `csstree-shorthand-expansion-compression` | JavaScript | 51% | P | P | P | F | P |
| 11 | `fd-deterministic-multi-key-sorting` | Rust | 27% | F | P | F | F | F |
| 12 | `oxvg-structural-selector-preservation` | Rust | 74% | P | P | P | P | P |

逐题观察：

- 4 道高历史通过率题里，只有 `GPT-5.5 medium` 在第 4 题失手；其余高通过率题基本全员通过。
- 4 道低历史通过率题是第 2、6、8、11 题。`GPT-5.5 high` 通过其中 3 题，是本批次拉开差距的主要原因。
- 第 6 题只有 `GPT-5.5 medium` 通过，说明 medium 并非简单弱化版；它在某些任务形态上可能更少过度探索或更贴近正确路径。
- 第 11 题只有 `GPT-5.5 high` 通过，且历史通过率只有 27%，这是 high 当前领先的关键单题。
- 第 9 题 `GPT-5.5 high` 未过，而其他 4 个 GPT 配置均通过，提示单次结果仍有随机性，不能只用一批数据给模型定性。

## 近几天趋势

`current.json` 对 5 个 GPT 配置提供了近期样本。按当前抓取数据汇总：

| 配置 | 样本数 | 平均 IQ | 平均通过数 | 最高 IQ | 最低 IQ | 当前批次 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| GPT-5.5 xhigh | 10 | 82.5 | 6.6/12 | 125.0 | 50.0 | 87.5 |
| GPT-5.5 high | 10 | 90.0 | 7.2/12 | 125.0 | 62.5 | 125.0 |
| GPT-5.5 medium | 10 | 90.0 | 7.2/12 | 112.5 | 62.5 | 100.0 |
| GPT-5.4 xhigh | 10 | 80.0 | 6.4/12 | 100.0 | 62.5 | 100.0 |
| GPT-5.4 high | 2 | 87.5 | 7.0/12 | 100.0 | 75.0 | 100.0 |

趋势判断：

- `GPT-5.5 high` 和 `GPT-5.5 medium` 的近期平均都在 90.0，但 high 的上限更高，medium 的效率更好。
- `GPT-5.5 xhigh` 波动最大，既有 125.0，也有 50.0；当前 87.5 不算灾难，但与成本不匹配。
- `GPT-5.4 xhigh` 近期平均最低，但当前批次回到 100.0，说明单日质量可能受服务状态、任务随机路径或资源调度影响。
- `GPT-5.4 high` 样本太少，只能说明 6月27日两批表现可用，不能直接做长期稳定性结论。

## 额度校准与成本含义

`current.json` 的 `quota_calibration` 和 `quota_radar` 给出了一个重要背景：站点不仅跑模型质量测试，还用这批任务反推 Codex 用量额度。

当前校准参数：

- 校准批次：`model-iq-deepswe-12-v1-4configs-pool24-20260627pm`
- 有效任务：60/60
- 并发：24
- 校准成本：$129.242303
- 总 tokens：164,360,454
- 主窗口：5h quota window
- 原始 5h 用量变化：42%
- 测量任务自耗修正：1%
- 修正后变化：41%
- 20x Pro 5h 额度估算：$315.23
- 20x Pro 7d 额度估算：$1,891.38
- 5x Pro 5h/7d 估算：$78.81 / $472.85
- Plus 5h/7d 估算：$15.76 / $94.57

站点页面给出的换算逻辑可以概括为：

```text
20x Pro 5h 额度 = 本批成本 / (原始用量变化 - 自耗修正) * 100
               = 129.24 / (42% - 1%) * 100
               = 315.23
```

这类额度换算有两个工程含义：

- 单次模型 IQ 测试很重，本批多模型测试页面显示等价 API 费用约 $126.51；校准口径成本是 $129.24。不要把它当成轻量 smoke test。
- 额度估算依赖单账号、单窗口和当时服务状态。它适合观察趋势，不适合承诺不同账号、地区或订阅层级的绝对额度。

## 与 reset 雷达的关系

同一个 `current.json` 还包含 Codex reset/window 预测字段。当前快照显示：

- `window.open = false`
- `recommended_action = wait`
- 24h reset 概率：0.39
- 48h reset 概率：0.51
- 预测等级：`medium_high`

这些字段用于判断 Codex 用量限制、官方窗口和社区反馈压力，不应和模型 IQ 混为一谈。服务侧事故、额度异常或 reset 补偿可能解释某些体验波动，但不能单独证明某个模型“变聪明”或“降智”。

## 数据边界与风险

1. 样本量小：每批只有 12 题，单题权重 12.5 IQ。一次偶然失败会显著改变分数。
2. 任务固定：固定任务便于纵向比较，但可能让结果偏向这些仓库、语言和问题类型。
3. 页面与 JSON 字段口径不同：页面表格的“耗时”与 JSON `wall_seconds` 不一致，文档中已按页面表格解释截图。
4. Opus 不进趋势：`Opus 4.8 high` 只是参考列，不能和 GPT 趋势线做同等历史比较。
5. 价格和额度会变：费用、cache 命中、额度窗口都依赖当时服务状态和定价策略，后续必须重新抓取。
6. 不等价于真实项目胜率：DeepSWE 固定题比真实需求更可控；真实项目还会受仓库规模、测试质量、上下文噪声、权限和人工提示质量影响。

## 复核命令

```bash
curl -fsSL https://codexradar.com/current.json | jq '.model_iq.latest'
curl -fsSL https://codexradar.com/current.json | jq '.model_iq.comparisons | keys'
curl -fsSL https://codexradar.com/current.json | jq '.model_iq.quota_radar'
curl -fsSL https://codexradar.com/ | rg -n "本次多模型指标|固定评测任务集|Opus 4.8"
```

如果要更新本文，建议先重新抓取 `current.json`，再核对页面 HTML 中的表格和任务集，因为部分页面展示字段没有完整进入 JSON。
