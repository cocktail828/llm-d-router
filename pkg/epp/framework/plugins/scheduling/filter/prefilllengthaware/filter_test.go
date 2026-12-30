package prefilllengthaware

import (
	"encoding/json"
	fwkrequest "github.com/llm-d/llm-d-router/pkg/epp/framework/common/request"
	fwkdl "github.com/llm-d/llm-d-router/pkg/epp/framework/interface/datalayer"
	fwksched "github.com/llm-d/llm-d-router/pkg/epp/framework/interface/scheduling"
	attrprefix "github.com/llm-d/llm-d-router/pkg/epp/framework/plugins/datalayer/attribute/prefix"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/types"
	"strings"
	"testing"
)

func endpoint(name, label string, cached int) fwksched.Endpoint {
	labels := map[string]string{}
	if label != "" {
		labels[DefaultLabel] = label
	}
	ep := fwksched.NewEndpoint(&fwkdl.EndpointMetadata{ID: types.NamespacedName{Name: name}, Labels: labels}, fwkdl.NewMetrics(), fwkdl.NewAttributes())
	ep.Put(attrprefix.PrefixCacheMatchInfoDataKey, attrprefix.NewPrefixCacheMatchInfo(0, 1, 1).WithCachedBlockCount(cached))
	return ep
}
func request(n int) *fwksched.InferenceRequest {
	return &fwksched.InferenceRequest{Body: &fwkrequest.InferenceRequestBody{TokenizedRequest: &fwkrequest.TokenizedRequest{Prompts: []fwkrequest.PromptTokens{{TokenIDs: make([]uint32, n)}}}}}
}
func names(eps []fwksched.Endpoint) []string {
	out := make([]string, len(eps))
	for i, e := range eps {
		out[i] = e.GetMetadata().ID.Name
	}
	return out
}
func newFilter(t *testing.T, raw string) *Filter {
	t.Helper()
	p, err := Factory("test", json.NewDecoder(strings.NewReader(raw)), nil)
	require.NoError(t, err)
	return p.(*Filter)
}
func TestPrefillRangesAndPrefixHit(t *testing.T) {
	f := newFilter(t, `{"label":"llm-d.ai/prefill-length-range"}`)
	eps := []fwksched.Endpoint{endpoint("short", "0-8192", 0), endpoint("medium", "8193-32768", 0), endpoint("long", "32769-", 0)}
	require.Equal(t, []string{"short"}, names(f.Filter(t.Context(), request(8192), eps)))
	require.Equal(t, []string{"medium"}, names(f.Filter(t.Context(), request(9000), eps)))
	require.Equal(t, []string{"long"}, names(f.Filter(t.Context(), request(40000), eps)))
	hit := []fwksched.Endpoint{endpoint("short-hit", "0-8192", 5000), endpoint("medium-miss", "8193-32768", 0)}
	require.Equal(t, []string{"short-hit", "medium-miss"}, names(f.Filter(t.Context(), request(9000), hit)))
}
func TestPrefillOpenLowerAndUpwardEscape(t *testing.T) {
	f := newFilter(t, `{"allowUpwardEscape":true}`)
	eps := []fwksched.Endpoint{endpoint("medium", "8193-32768", 0), endpoint("long", "32769-", 0)}
	require.Equal(t, []string{"medium"}, names(f.Filter(t.Context(), request(9000), eps)))
	require.Equal(t, []string{"medium"}, names(f.Filter(t.Context(), request(100), []fwksched.Endpoint{endpoint("medium", "8193-", 0), endpoint("long", "32769-", 0)})))
	f = newFilter(t, `{}`)
	require.Empty(t, f.Filter(t.Context(), request(100), []fwksched.Endpoint{endpoint("medium", "8193-", 0)}))
}
func TestPrefillDefaultsAndValidation(t *testing.T) {
	f := newFilter(t, `{}`)
	require.Equal(t, DefaultLabel, f.label)
	require.False(t, f.allowUpwardEscape)
	_, err := Factory("test", json.NewDecoder(strings.NewReader(`{"label":""}`)), nil)
	require.Error(t, err)
	for _, v := range []string{"x", "1", "9-3"} {
		_, err := parseRange(v)
		require.Error(t, err)
	}
}

func TestPrefillScoreUsesRangeAndUpwardEscape(t *testing.T) {
	f := newFilter(t, `{"allowUpwardEscape":true}`)
	narrow := endpoint("narrow", "0-100", 0)
	wide := endpoint("wide", "0-10000", 0)
	higher := endpoint("higher", "101-200", 0)
	unknown := endpoint("unknown", "other", 0)
	scores := f.Score(t.Context(), request(50), []fwksched.Endpoint{narrow, wide, higher, unknown})
	require.Greater(t, scores[narrow], scores[wide])
	require.Greater(t, scores[wide], scores[higher])
	require.Greater(t, scores[unknown], 0.0)
	scores = f.Score(t.Context(), request(150), []fwksched.Endpoint{narrow, higher})
	require.Greater(t, scores[higher], scores[narrow])
}
