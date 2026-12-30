# Prefill Length Aware

`prefill-length-aware` filters and scores endpoints by the prefill token work remaining after each endpoint's prefix-cache hit. The remaining work is computed as `max(prompt tokens - cached prefix tokens, 0)` for each endpoint.

Pods declare an inclusive range with `llm-d.ai/prefill-length-range`, such as `0-8192`, `8193-32768`, `32769-` for no upper bound, or `-8192` for no lower bound. An empty lower bound means zero and an empty upper bound means no upper limit.

Parameters are `label`, which defaults to `llm-d.ai/prefill-length-range`, and `allowUpwardEscape`, which defaults to false. When enabled and no endpoint range contains the remaining work, the filter selects the nearest higher range. It never falls back to a lower range. Missing or invalid labels use the highest configured range.

The scorer gives in-range endpoints scores above the fallback band, preferring narrower ranges and suitable headroom. Higher ranges selected by upward escape receive a lower proximity score.
