package search

import (
	"slices"
	"strings"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/reputation"
	"github.com/IdioticRemi/ze-search/internal/search/urlnorm"
)

var oppositeTag = map[api.DomainTag]api.DomainTag{
	api.DomainTagTrusted:    api.DomainTagUnreliable,
	api.DomainTagUnreliable: api.DomainTagTrusted,
}

var tagOrder = []api.DomainTag{
	api.DomainTagPaywall,
	api.DomainTagConsentWall,
	api.DomainTagUnreliable,
	api.DomainTagTrusted,
}

// HostPolicy resolves site rules, owner tags, dismissals and bundled lists for
// a host. It is built once per request and shared by search ranking and
// per-article paywall checks so precedence rules cannot drift.
type HostPolicy struct {
	rules      map[string]api.DomainAction
	tags       map[string]api.DomainTags
	tagEffects map[api.DomainTag]api.TagEffect
	lists      []*reputation.List
}

// HostResolution is the effective rule, ranking action, tags, list matches and
// dismissals for one host.
type HostResolution struct {
	Rule         api.DomainAction
	Effect       api.DomainAction
	EffectTag    api.DomainTag
	EffectSource string
	Tags         []api.DomainTag
	ListTags     []api.ListTag
	Dismissed    map[api.DomainTag]bool
}

func NewHostPolicy(rules []api.DomainRule, tags []api.DomainTags, tagEffects map[api.DomainTag]api.TagEffect, lists []*reputation.List) *HostPolicy {
	ruleMap := make(map[string]api.DomainAction, len(rules))
	for _, r := range rules {
		if d := urlnorm.ASCIIHost(r.Domain); d != "" {
			ruleMap[d] = r.Action
		}
	}
	tagMap := make(map[string]api.DomainTags, len(tags))
	for _, s := range tags {
		d := urlnorm.ASCIIHost(s.Domain)
		if d == "" {
			continue
		}
		cur := tagMap[d]
		cur.Domain = d
		for _, t := range s.Tags {
			if !slices.Contains(cur.Tags, t) {
				cur.Tags = append(cur.Tags, t)
			}
		}
		for _, t := range s.Dismissed {
			if !slices.Contains(cur.Dismissed, t) {
				cur.Dismissed = append(cur.Dismissed, t)
			}
		}
		tagMap[d] = cur
	}
	return &HostPolicy{
		rules:      ruleMap,
		tags:       tagMap,
		tagEffects: tagEffects,
		lists:      lists,
	}
}

// Resolve walks host toward its parent domains; longest explicit rule wins,
// tags and dismissals accumulate, and owner tags/dismissals override lists.
// The input has already had its first www. label removed, if present.
func (p *HostPolicy) Resolve(host string) HostResolution {
	host = urlnorm.ASCIIHost(host)
	if host == "" {
		return HostResolution{}
	}
	var action api.DomainAction
	var ruleDomain string
	collected := map[api.DomainTag]bool{}
	dismissed := map[api.DomainTag]bool{}
	var listed []api.ListTag
	matched := map[string]bool{} // per list: the longest match wins

	for cur := host; cur != ""; {
		if a, ok := p.rules[cur]; ok && action == "" {
			action = a
			ruleDomain = cur
		}
		for _, tag := range p.tags[cur].Tags {
			collected[tag] = true
		}
		for _, tag := range p.tags[cur].Dismissed {
			dismissed[tag] = true
		}
		for _, l := range p.lists {
			tag, ok := l.Tag(cur)
			if !ok || matched[l.Meta.ID] {
				continue
			}
			matched[l.Meta.ID] = true
			if !slices.ContainsFunc(listed, func(t api.ListTag) bool { return t.Tag == tag }) {
				listed = append(listed, api.ListTag{Tag: tag, List: l.Meta.ID, Domain: cur})
			}
		}
		_, rest, ok := strings.Cut(cur, ".")
		if !ok {
			break
		}
		cur = rest
	}

	var listedSources map[api.DomainTag]string
	if len(listed) != 0 {
		listedSources = make(map[api.DomainTag]string, len(listed))
	}
	for _, t := range listed {
		if !collected[t.Tag] && !dismissed[t.Tag] && !collected[oppositeTag[t.Tag]] {
			collected[t.Tag] = true
			listedSources[t.Tag] = t.List
		}
	}

	var outTags []api.DomainTag
	strongest := 0
	var strongestTag api.DomainTag
	for _, tag := range tagOrder {
		if !collected[tag] {
			continue
		}
		outTags = append(outTags, tag)
		effect := p.tagEffects[tag]
		strength := map[api.TagEffect]int{api.TagEffectHide: 3, api.TagEffectLower: 2, api.TagEffectRaise: 1}[effect]
		if strength > strongest {
			strongest = strength
			strongestTag = tag
		}
	}

	rule := action
	if action == "" {
		switch strongest {
		case 3:
			action = api.DomainActionBlock
		case 2:
			action = api.DomainActionLower
		case 1:
			action = api.DomainActionRaise
		}
	}

	var effectTag api.DomainTag
	var effectSource string
	if action != "" {
		if rule != "" {
			effectSource = ruleDomain
		} else {
			effectTag = strongestTag
			effectSource = listedSources[strongestTag]
		}
	}

	return HostResolution{
		Rule:         rule,
		Effect:       action,
		EffectTag:    effectTag,
		EffectSource: effectSource,
		Tags:         outTags,
		ListTags:     listed,
		Dismissed:    dismissed,
	}
}
