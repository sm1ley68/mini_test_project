package main

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

type ExtraWork struct {
	Code     string `json:"code"`
	Label    string `json:"label"`
	Count    int    `json:"count,omitempty"`
	Variant  string `json:"variant,omitempty"`
	Evidence string `json:"evidence"`
	Deferral string `json:"deferral,omitempty"`
}

type workCandidate struct {
	Code          string `json:"code"`
	Label         string `json:"label"`
	Quantity      int    `json:"quantity"`
	QuantityQuote string `json:"quantityQuote"`
	Variant       string `json:"variant"`
	Evidence      string `json:"evidence"`
}

var workCodePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{2,47}$`)
var workNumber = regexp.MustCompile(`(?i)(?:^|[\s(])([0-9]+|одна|одну|один|одно|две|два|три|четыре|пять|шесть|семь|восемь|девять|десять)(?:$|\s|[),.;])`)
var workException = regexp.MustCompile(`(?i)не (?:надо|нужн[а-яё]*|мойте|чистить|почистить|мыть|будем)|(?:снаружи|изнутри)\s+или|может быть|если понадобится|не уверен`)
var workRequest = regexp.MustCompile(`(?i)помыть|помойте|почистить|почистите|чистка|убрать|уберите|ещ[её]|заодно|плюс|нужно|нужна|обработать|протереть|протрите`)
var fractionalWork = regexp.MustCompile(`[0-9][.,][0-9]`)

func workPhrase(text string) string {
	var out []string
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		out = append(out, strings.ReplaceAll(word, "ё", "е"))
	}
	return strings.Join(out, " ")
}

func containsWorkPhrase(text, phrase string) bool {
	return phrase != "" && strings.Contains(" "+workPhrase(text)+" ", " "+workPhrase(phrase)+" ")
}

func workQuantity(text string) int {
	if fractionalWork.MatchString(text) {
		return 0
	}
	hit := workNumber.FindStringSubmatch(text)
	if hit == nil {
		return 0
	}
	if strings.EqualFold(hit[1], "одна") || strings.EqualFold(hit[1], "одну") {
		return 1
	}
	return countWord(strings.ToLower(hit[1]))
}

func clauseNegatesWork(text, evidence string) bool {
	for _, clause := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(".!?;\n", r) }) {
		if strings.Contains(clause, evidence) && workException.MatchString(clause) {
			return true
		}
	}
	return false
}

type fallbackWork struct {
	code, label string
	pattern     *regexp.Regexp
}

var fallbackWorks = []fallbackWork{
	{"fridge_inside", "Мытьё холодильника изнутри", regexp.MustCompile(`(?i)(?:холодильник[а-яё]*\s+(?:изнутри|внутри)|(?:изнутри|внутри)\s+холодильник[а-яё]*)`)},
	{"sofa_cleaning", "Чистка дивана", regexp.MustCompile(`(?i)(?:химчистк[а-яё]*|почист[а-яё]*|чистк[а-яё]*|отчист[а-яё]*)[^.!?;]{0,40}диван[а-яё]*`)},
	{"balcony_cleaning", "Уборка балкона", regexp.MustCompile(`(?i)(?:уборк[а-яё]*|убра[а-яё]*|убер[а-яё]*|помы[а-яё]*)[^.!?;]{0,30}балкон[а-яё]*`)},
	{"carpet_cleaning", "Чистка ковра", regexp.MustCompile(`(?i)(?:химчистк[а-яё]*|почист[а-яё]*|чистк[а-яё]*)[^.!?;]{0,40}ков[её]?р[а-яё]*`)},
}

func workMatchesRule(work ExtraWork, rule PricingRule) bool {
	return slices.ContainsFunc(rule.Aliases, func(phrase string) bool { return containsWorkPhrase(work.Evidence, phrase) })
}

func collectExtraWork(text string, candidates []workCandidate, rules map[string]PricingRule) []ExtraWork {
	var works []ExtraWork
	add := func(work ExtraWork) {
		if !slices.ContainsFunc(works, func(existing ExtraWork) bool { return existing.Code == work.Code }) {
			works = append(works, work)
			return
		}
		for i, existing := range works {
			if existing.Code == work.Code {
				if existing.Evidence != work.Evidence && !strings.Contains(existing.Evidence, work.Evidence) &&
					!strings.Contains(work.Evidence, existing.Evidence) {
					works[i].Count = 0
					works[i].Variant = ""
				}
				return
			}
		}
	}
	if oven := requestedOven(text); oven != nil {
		add(ExtraWork{Code: ovenCode, Label: ovenLabel, Count: oven.Count, Variant: oven.Kind, Evidence: oven.Evidence})
	}
	for _, clause := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(".!?;\n", r) }) {
		clause = strings.TrimSpace(clause)
		if workException.MatchString(clause) {
			continue
		}
		for _, known := range fallbackWorks {
			if evidence := known.pattern.FindString(clause); evidence != "" {
				// Quantity belongs to this add-on only when its noun follows the number.
				q := boundedWorkQuantity(clause, evidence)
				add(ExtraWork{Code: known.code, Label: known.label, Evidence: evidence, Count: q})
			}
		}
	}
	for _, proposed := range candidates {
		if !editableWorkCode(proposed.Code) || !enough(proposed.Label, 3, 80) ||
			!enough(proposed.Evidence, 4, 240) || !strings.Contains(text, proposed.Evidence) ||
			workException.MatchString(proposed.Evidence) || clauseNegatesWork(text, proposed.Evidence) ||
			proposed.Code == ovenCode || ovenWord.MatchString(proposed.Evidence) {
			continue
		}
		work := ExtraWork{Code: proposed.Code, Label: strings.TrimSpace(proposed.Label), Evidence: proposed.Evidence}
		if proposed.Quantity > 0 && proposed.Quantity <= 100 && enough(proposed.QuantityQuote, 1, 120) &&
			strings.Contains(proposed.Evidence, proposed.QuantityQuote) && workQuantity(proposed.QuantityQuote) == proposed.Quantity {
			work.Count = proposed.Quantity
		}
		if enough(proposed.Variant, 2, 60) && containsWorkPhrase(proposed.Evidence, proposed.Variant) {
			work.Variant = workPhrase(proposed.Variant)
		}
		var matches []string
		for code, rule := range rules {
			if code != ovenCode && workMatchesRule(work, rule) {
				matches = append(matches, code)
			}
		}
		if len(matches) == 1 {
			work.Code, work.Label = matches[0], rules[matches[0]].Label
		} else if len(matches) > 1 {
			// A phrase covered by overlapping published rules requires a human decision.
			work.Code = "ambiguous_work"
		}
		merged := false
		for i, existing := range works {
			if existing.Code == ovenCode || !(existing.Code == work.Code ||
				strings.Contains(work.Evidence, existing.Evidence)) {
				continue
			}
			if len(matches) > 0 {
				works[i].Code, works[i].Label = work.Code, work.Label
			}
			if strings.Contains(work.Evidence, existing.Evidence) || strings.Contains(existing.Evidence, work.Evidence) {
				if len(work.Evidence) > len(existing.Evidence) {
					works[i].Evidence = work.Evidence
				}
				if existing.Count == 0 {
					works[i].Count = work.Count
				}
				works[i].Variant = work.Variant
				merged = true
				break
			}
		}
		if !merged && len(works) < 10 {
			add(work)
		}
	}
	if len(candidates) == 0 {
		for _, clause := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(".!?;\n", r) }) {
			clause = strings.TrimSpace(clause)
			if !workRequest.MatchString(clause) || workException.MatchString(clause) || ovenWord.MatchString(clause) {
				continue
			}
			for code, rule := range rules {
				if code == ovenCode {
					continue
				}
				if slices.ContainsFunc(works, func(work ExtraWork) bool { return work.Code == code || strings.Contains(clause, work.Evidence) }) {
					continue
				}
				for _, alias := range rule.Aliases {
					if len(strings.Fields(alias)) < 2 || !containsWorkPhrase(clause, alias) {
						continue
					}
					work := ExtraWork{Code: code, Label: rule.Label, Evidence: clause, Count: workQuantity(alias)}
					if containsWorkPhrase(clause, rule.Variant) {
						work.Variant = rule.Variant
					}
					add(work)
					break
				}
			}
		}
	}
	slices.SortStableFunc(works, func(left, right ExtraWork) int {
		return strings.Index(text, left.Evidence) - strings.Index(text, right.Evidence)
	})
	return works
}

var afterQuantity = regexp.MustCompile(`(?i)(?:^|\s)([0-9]+|одна|одну|один|одно|две|два|три|четыре|пять|шесть|семь|восемь|девять|десять)\s+(?:бытов[а-яё]*\s+)?(?:холодильник|диван|балкон|ков[её]?р)[а-яё]*`)

func boundedWorkQuantity(clause, evidence string) int {
	index := strings.Index(clause, evidence)
	// Use a single local match. The rest of the clause may contain apartment area or a different count.
	start := max(0, index-30)
	hit := afterQuantity.FindStringSubmatch(clause[start : index+len(evidence)])
	if hit == nil {
		return 0
	}
	if n, err := strconv.Atoi(hit[1]); err == nil && n > 100 {
		return 101
	}
	return workQuantity(hit[1])
}
