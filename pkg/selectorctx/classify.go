package selectorctx

import (
	"strings"
)

// Category — категория сложности вопроса.
type Category string

const (
	CatSimple  Category = "simple"
	CatMedium  Category = "medium"
	CatComplex Category = "complex"
)

// Spec — специфика вопроса (что за домен).
type Spec string

const (
	SpecFact  Spec = "fact"
	SpecCode  Spec = "code"
	SpecImage Spec = "image"
)

const lowConfidenceThreshold = 0.5

func classifyScore(score float64) Category {
	switch {
	case score < 0.25:
		return CatSimple
	case score < 0.65:
		return CatMedium
	default:
		return CatComplex
	}
}

var codeKeywords = []string{"код", "коде", "функци", "refactor", "рефактор", "test", "тест", "баг", "bug", "deb", "отлад", "go ", "python", "javascript", ".go", ".py", ".js", "compile", "сборк", "архитектур", "программ"}
var imageKeywords = []string{"картинк", "изображени", "сгенерируй картинку", "нарисуй", "image", "draw", "логотип", "иллюстрац", "фото "}

func detectSpec(q string) Spec {
	lq := " " + strings.ToLower(q) + " "
	for _, kw := range imageKeywords {
		if strings.Contains(lq, kw) {
			return SpecImage
		}
	}
	for _, kw := range codeKeywords {
		if strings.Contains(lq, kw) {
			return SpecCode
		}
	}
	return SpecFact
}
