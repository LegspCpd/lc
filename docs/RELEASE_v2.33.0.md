# lc v2.33.0 — 探针报告的可选手工延迟排序

发布日期：待正式发布后回填。

本版给实验性 `lc probe` 增加默认关闭的 `-rank` 报告排序。它只对**本次**
探测已得到的结果做稳定排序，为运维人员调整优先级提供当次参考，不改变
测量方法、探测顺序、超时、退出码、fleet 配置、运行中路由或服务端。

## 命令与排序口径

```sh
# 单轮：成功节点按包含握手与控制往返的 latency_ms 升序
lc probe -config fleet.json -rank

# 多轮：成功节点按取整后样本的 rtt_median_ms 升序，并输出稳定 JSON
lc probe -config fleet.json -samples 5 -rank -json
```

- 不指定 `-rank` 时行为与报告形状不变，节点仍按配置顺序输出；多轮仍只
  追加 `samples`、`rtt_ms`、`rtt_min_ms`、`rtt_median_ms`、`rtt_max_ms`。
- 指定 `-rank` 时，成功节点排在所有失败节点之前。`-samples 1` 按
  `latency_ms` 升序；`-samples N`（`N > 1`）只按 `rtt_median_ms` 升序。
  多轮排序不把 `latency_ms` 用作同分决胜，也不计算新的加权分数。
- 同分的成功节点保留原配置相对顺序；失败节点彼此也保留原配置相对顺序。
  只重排报告，不修改延迟值、样本、错误文本、传输名或节点名。
- 人类可读输出只改变行的顺序，行格式不变。JSON 的 `format` 仍为
  `lc.probe.v1`；只有显式指定 `-rank` 才在顶层追加 `ranked_by`，值为
  `"latency_ms"` 或 `"rtt_median_ms"`，不增加每节点名次字段。
- 成功、失败、超时与中断的定义不变。任一节点失败仍先输出完整报告，再以
  非零退出；失败节点只是被排在成功节点之后，并不会被省略或伪装成可用。

`-rank` 是一次诊断的人工排序辅助。`latency_ms` 包含外层建立、握手与首轮
控制回复；多轮中位数只概括控制面样本，忽略离散度、历史失败和容量。
所以排名第一不保证吞吐、丢包、数据面或长期质量最优，不构成自动选路、
健康阈值、SLA 或节点容量证明。工具不写回 `fleet.json`，不切换运行中
fleet 的 `priority` / `round-robin` 策略或冷却状态，也不迁移连接。多轮
排名仍受 `-timeout` 的每节点总预算、会话上限和临时探针限制；详见
[PROBE.md](PROBE.md) 与 [FLEET.md](FLEET.md)。

## 实现、兼容与测试

- [探针命令行](../cmd/lc/probe.go)：`rankProbeResults` 使用稳定排序；
  仅 `runProbe` 收集全部结果后调用，未指定 `-rank` 时完全不进入排序。
  参数、采样、网络和输出错误路径沿用 v2.32.0，不修改 Go `ProbeControl`
  或客户端/服务端协议。
- [命令行测试](../cmd/lc/probe_test.go)：新增单轮延迟排序、失败置后与
  稳定同分；多轮中位数优先于建立耗时、同分保留配置顺序；排序不改写数据；
  `ranked_by` 仅显式排序后出现；JSON 首项及人类可读行顺序同步变化。
- 文档同步 README、PROBE、FLEET 和路线图；本版不改 WebUI、依赖、构建
  矩阵、安装脚本、协议帧或配置 schema。

## 自动化验证与正式发布

待候选与正式标签的 GitHub Actions 结果及公开产物校验完成后回填。
