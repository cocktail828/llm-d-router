package prefilllengthaware

import (
	"context"
	"encoding/json"
	"fmt"
	fwkrequest "github.com/llm-d/llm-d-router/pkg/epp/framework/common/request"
	"github.com/llm-d/llm-d-router/pkg/epp/framework/interface/plugin"
	"github.com/llm-d/llm-d-router/pkg/epp/framework/interface/scheduling"
	attrprefix "github.com/llm-d/llm-d-router/pkg/epp/framework/plugins/datalayer/attribute/prefix"
	tokenproducer "github.com/llm-d/llm-d-router/pkg/epp/framework/plugins/requesthandling/dataproducer/tokenizer"
	"math"
	"strconv"
	"strings"
)

const (
	PluginType   = "prefill-length-aware"
	DefaultLabel = "llm-d.ai/prefill-length-range"
)

type parameters struct {
	Label             string `json:"label"`
	AllowUpwardEscape bool   `json:"allowUpwardEscape"`
}
type tokenRange struct{ min, max int }

func (r tokenRange) contains(v int) bool { return v >= r.min && v <= r.max }

type Filter struct {
	typedName         plugin.TypedName
	label             string
	allowUpwardEscape bool
}

var _ scheduling.Filter = (*Filter)(nil)
var _ scheduling.Scorer = (*Filter)(nil)
var _ plugin.ConsumerPlugin = (*Filter)(nil)

func Factory(name string, d *json.Decoder, _ plugin.Handle) (plugin.Plugin, error) {
	p := parameters{Label: DefaultLabel}
	if d != nil {
		if err := d.Decode(&p); err != nil {
			return nil, fmt.Errorf("failed to parse %q parameters: %w", PluginType, err)
		}
	}
	if p.Label == "" {
		return nil, fmt.Errorf("%s label must not be empty", PluginType)
	}
	if name == "" {
		name = PluginType
	}
	return &Filter{typedName: plugin.TypedName{Type: PluginType, Name: name}, label: p.Label, allowUpwardEscape: p.AllowUpwardEscape}, nil
}
func (f *Filter) TypedName() plugin.TypedName         { return f.typedName }
func (f *Filter) Category() scheduling.ScorerCategory { return scheduling.Affinity }
func (f *Filter) Consumes() plugin.DataDependencies {
	return plugin.DataDependencies{Required: map[plugin.DataKey]any{tokenproducer.TokenizedPromptDataKey: fwkrequest.TokenizedRequest{}, attrprefix.PrefixCacheMatchInfoDataKey: attrprefix.PrefixCacheMatchInfo{}}}
}

type candidate struct {
	ep scheduling.Endpoint
	r  tokenRange
}

func (f *Filter) Filter(_ context.Context, req *scheduling.InferenceRequest, eps []scheduling.Endpoint) []scheduling.Endpoint {
	prompt := promptTokens(req)
	ranges, highest := collectRanges(eps, f.label)
	primary := []scheduling.Endpoint{}
	up := []candidate{}
	for _, ep := range eps {
		r, ok := ranges[ep]
		if !ok {
			r = highest
		}
		remaining := maxInt(prompt-cachedTokens(ep), 0)
		if r.contains(remaining) {
			primary = append(primary, ep)
		} else if r.min > remaining {
			up = append(up, candidate{ep, r})
		}
	}
	if len(primary) > 0 || !f.allowUpwardEscape {
		return primary
	}
	return nearestHigher(up)
}
func (f *Filter) Score(_ context.Context, req *scheduling.InferenceRequest, eps []scheduling.Endpoint) map[scheduling.Endpoint]float64 {
	prompt := promptTokens(req)
	ranges, highest := collectRanges(eps, f.label)
	out := make(map[scheduling.Endpoint]float64, len(eps))
	for _, ep := range eps {
		r, ok := ranges[ep]
		if !ok {
			r = highest
		}
		remaining := maxInt(prompt-cachedTokens(ep), 0)
		out[ep] = scoreRange(remaining, r, f.allowUpwardEscape)
	}
	return out
}
func collectRanges(eps []scheduling.Endpoint, label string) (map[scheduling.Endpoint]tokenRange, tokenRange) {
	m := map[scheduling.Endpoint]tokenRange{}
	h := tokenRange{min: 0, max: math.MaxInt}
	for _, ep := range eps {
		if raw, ok := labelValue(ep, label); ok {
			if r, err := parseRange(raw); err == nil {
				m[ep] = r
				if r.max > h.max || (r.max == h.max && r.min > h.min) {
					h = r
				}
			}
		}
	}
	return m, h
}
func scoreRange(value int, r tokenRange, allowEscape bool) float64 {
	if r.contains(value) {
		width := float64(r.max - r.min)
		if r.max == math.MaxInt {
			width = 1000000
		}
		widthScore := 1 / (1 + width/10000)
		headroom := float64(r.max - value)
		if r.max == math.MaxInt {
			headroom = 1000000
		}
		position := headroom / maxFloat(width, 1)
		return 0.3 + (0.7*widthScore+0.3*minFloat(position, 1))*0.7
	}
	if allowEscape && r.min > value {
		return 0.25 / (1 + float64(r.min-value)/1000)
	}
	return 0
}
func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func nearestHigher(c []candidate) []scheduling.Endpoint {
	if len(c) == 0 {
		return nil
	}
	n := math.MaxInt
	for _, x := range c {
		if x.r.min < n {
			n = x.r.min
		}
	}
	out := []scheduling.Endpoint{}
	for _, x := range c {
		if x.r.min == n {
			out = append(out, x.ep)
		}
	}
	return out
}
func promptTokens(r *scheduling.InferenceRequest) int {
	if r != nil && r.Body != nil && r.Body.TokenizedRequest != nil {
		return r.Body.TokenizedRequest.TokenCount()
	}
	return 0
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
func labelValue(ep scheduling.Endpoint, label string) (string, bool) {
	if ep == nil || ep.GetMetadata() == nil || ep.GetMetadata().Labels == nil {
		return "", false
	}
	v, ok := ep.GetMetadata().Labels[label]
	return v, ok
}
func cachedTokens(ep scheduling.Endpoint) int {
	raw, ok := ep.Get(attrprefix.PrefixCacheMatchInfoDataKey)
	if !ok {
		return 0
	}
	i, ok := raw.(*attrprefix.PrefixCacheMatchInfo)
	if !ok || i == nil {
		return 0
	}
	return i.CachedBlockCount() * i.BlockSizeTokens()
}
func parseRange(v string) (tokenRange, error) {
	p := strings.Split(v, "-")
	if len(p) != 2 {
		return tokenRange{}, fmt.Errorf("invalid range %q", v)
	}
	min, max := 0, math.MaxInt
	if strings.TrimSpace(p[0]) != "" {
		x, e := strconv.Atoi(strings.TrimSpace(p[0]))
		if e != nil || x < 0 {
			return tokenRange{}, fmt.Errorf("invalid range %q", v)
		}
		min = x
	}
	if strings.TrimSpace(p[1]) != "" {
		x, e := strconv.Atoi(strings.TrimSpace(p[1]))
		if e != nil || x < 0 {
			return tokenRange{}, fmt.Errorf("invalid range %q", v)
		}
		max = x
	}
	if min > max {
		return tokenRange{}, fmt.Errorf("invalid range %q", v)
	}
	return tokenRange{min, max}, nil
}
