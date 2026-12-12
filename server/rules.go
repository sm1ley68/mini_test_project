package main

import (
	"regexp"
	"strings"
)

var areaWithUnit = regexp.MustCompile(`(?i)(\d+(?:[.,]\d{1,2})?)\s*(?:м²|м2|кв\.?\s*м\.?|квадрат[а-яё]*)`)
var correction = regexp.MustCompile(`(?i)точнее|вернее|исправл|вместо|а лучше`)
var bareCorrection = regexp.MustCompile(`(?i)^\s*[,.!;—–-]?\s*(?:точнее|вернее)[,:\s]+(\d+(?:[.,]\d{1,2})?)(?:\s*[,!.;—–-]|\s*$)`)
var addressRule = regexp.MustCompile(`(?i)(?:адрес\s*[:–—]?\s*|улица\s+|ул\.\s*)([^\n.;!?]{3,100})`)
var modelRule = regexp.MustCompile(`(?i)модель\s*[:–—]?\s*([^.!?;\n]{2,100})`)
var symptomRule = regexp.MustCompile(`(?i)[^.!?;\n]{0,60}(?:не включается|не запускается|не сливает|не греет|не заряжается|протекает|выда[её]т ошибку|нет изображения)[^.!?;\n]{0,40}`)
var weekdayRule = regexp.MustCompile(`(?i)на выходных|в субботу|в воскресенье|в понедельник|во вторник|в среду|в четверг|в пятницу|на следующей неделе`)
var dateRule = regexp.MustCompile(`(?i)\b\d{4}-\d{2}-\d{2}\b|\b\d{1,2}\.\d{1,2}(?:\.\d{4})?\b|послезавтра|завтра|сегодня`)

type choiceRule struct {
	key     string
	pattern *regexp.Regexp
}

var cleaningRules = []choiceRule{
	{"renovation", regexp.MustCompile(`(?i)после\s+ремонта`)},
	{"deep", regexp.MustCompile(`(?i)генеральн[а-яё]*`)},
	{"routine", regexp.MustCompile(`(?i)поддерживающ[а-яё]*|обычн[а-яё]*\s+уборк[а-яё]*`)},
}

var repairRules = []choiceRule{
	{"laptop", regexp.MustCompile(`(?i)ноутбук[а-яё]*`)},
	{"washer", regexp.MustCompile(`(?i)стиральн[а-яё]*\s+машин[а-яё]*|стиралк[а-яё]*`)},
	{"tv", regexp.MustCompile(`(?i)телевизор[а-яё]*`)},
	{"phone", regexp.MustCompile(`(?i)телефон[а-яё]*|смартфон[а-яё]*`)},
}

func categorize(text, key string, options []choiceRule) Candidate {
	var result Candidate
	for _, option := range options {
		evidence := option.pattern.FindString(text)
		if evidence == "" {
			continue
		}
		if result.Value != "" {
			return Candidate{}
		}
		result = Candidate{Key: key, Evidence: evidence, Value: option.key}
	}
	return result
}

// The second result reports whether explicit area mentions require a review.
func ruleArea(text string) (Candidate, bool) {
	hits := areaWithUnit.FindAllStringSubmatchIndex(text, -1)
	if len(hits) == 0 {
		return Candidate{}, false
	}
	last := hits[len(hits)-1]
	result := Candidate{Key: "area", Evidence: text[last[0]:last[1]], Value: text[last[2]:last[3]]}
	if len(hits) == 1 {
		if bare := bareCorrection.FindStringSubmatch(text[last[1]:]); bare != nil {
			result.Previous, result.Evidence, result.Value = result.Evidence, strings.TrimSpace(bare[0]), bare[1]
		}
		return result, false
	}
	distinct := false
	for _, hit := range hits[:len(hits)-1] {
		a, oka := areaHundredths(text[hit[2]:hit[3]])
		b, okb := areaHundredths(result.Value)
		distinct = distinct || !oka || !okb || a != b
	}
	if distinct {
		prior := hits[len(hits)-2]
		if !correction.MatchString(text[prior[1]:last[0]]) {
			return Candidate{}, true
		}
		result.Previous = text[prior[0]:prior[1]]
	}
	return result, false
}

func ruleExtraction(service Service, text, today string) []Candidate {
	var fields []Candidate
	if hits := dateRule.FindAllStringIndex(text, -1); len(hits) == 1 && !weekdayRule.MatchString(text) {
		hit := hits[0]
		trailing := strings.ToLower(strings.TrimSpace(text[hit[1]:]))
		if !strings.HasPrefix(trailing, "м²") && !strings.HasPrefix(trailing, "м2") &&
			!strings.HasPrefix(trailing, "кв") {
			evidence := text[hit[0]:hit[1]]
			fields = append(fields, Candidate{Key: "date", Evidence: evidence, Value: resolveDate(evidence, today)})
		}
	}
	if service.ID == "cleaning" {
		area, _ := ruleArea(text)
		fields = append(fields, categorize(text, "kind", cleaningRules), area)
		if address := addressRule.FindStringSubmatch(text); address != nil {
			fields = append(fields, Candidate{Key: "address", Evidence: address[0], Value: strings.TrimSpace(address[1])})
		}
		return fields
	}
	fields = append(fields, categorize(text, "device", repairRules))
	if model := modelRule.FindStringSubmatch(text); model != nil {
		fields = append(fields, Candidate{Key: "model", Evidence: model[0], Value: strings.TrimSpace(model[1])})
	}
	if symptom := symptomRule.FindString(text); symptom != "" {
		fields = append(fields, Candidate{Key: "symptom", Evidence: symptom, Value: strings.TrimSpace(symptom)})
	}
	return fields
}
