package search

import (
	"errors"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"metrofind/internal/domain"
	"metrofind/internal/metro"
)

const maxStationHops = 2

var tokenPattern = regexp.MustCompile(`[^\p{L}\p{N}-]+`)

var stopWords = map[string]struct{}{
	"а": {}, "без": {}, "был": {}, "была": {}, "были": {}, "в": {}, "вагоне": {}, "вчера": {},
	"где": {}, "и": {}, "из": {}, "или": {}, "как": {}, "мне": {}, "мой": {}, "моя": {}, "на": {},
	"не": {}, "но": {}, "он": {}, "она": {}, "около": {}, "потерял": {}, "потеряла": {}, "потеря": {},
	"примерно": {}, "с": {}, "сегодня": {}, "там": {}, "то": {}, "у": {}, "это": {}, "я": {},
}

var categoryGroups = [][]string{
	{"рюкзак", "ранец"},
	{"кошелек", "бумажник", "портмоне"},
	{"телефон", "смартфон", "айфон", "iphone"},
	{"ключ", "ключи", "брелок"},
	{"зонт", "зонтик"},
	{"наушники", "гарнитура", "airpods", "earpods"},
	{"чемодан", "багаж"},
	{"пакет", "сумка"},
	{"очки", "оправа"},
	{"книга", "учебник"},
	{"папка", "документы"},
	{"кружка", "термокружка"},
	{"браслет", "цепочка"},
	{"перчатки", "варежки"},
}

var colorTokens = map[string]struct{}{
	"черн": {}, "бел": {}, "сер": {}, "син": {}, "голуб": {}, "красн": {}, "зелен": {},
	"желт": {}, "оранж": {}, "фиолет": {}, "розов": {}, "коричнев": {}, "бежев": {}, "графитов": {},
	"серебрист": {}, "золотист": {}, "темно-син": {}, "темносин": {},
}

type Service struct {
	graph *metro.Graph
}

func New(graph *metro.Graph) *Service { return &Service{graph: graph} }

func (s *Service) ValidateRequest(req domain.SearchRequest) error {
	if len([]rune(strings.TrimSpace(req.Description))) < 3 {
		return errors.New("опишите вещь минимум тремя символами")
	}
	if len([]rune(strings.TrimSpace(req.Description))) > 1500 {
		return errors.New("описание не должно превышать 1500 символов")
	}
	if _, err := time.Parse("2006-01-02", req.LostDate); err != nil {
		return errors.New("дата должна быть в формате YYYY-MM-DD")
	}
	if strings.TrimSpace(req.Station) == "" {
		return errors.New("выберите станцию")
	}
	if s.graph == nil || !s.graph.HasStation(req.Station) {
		return errors.New("выберите станцию из списка")
	}
	return nil
}

func (s *Service) Rank(req domain.SearchRequest, candidates []domain.FoundItem) []domain.SearchResult {
	queryTokens := tokenSet(req.Description)
	results := make([]domain.SearchResult, 0, len(candidates))
	for _, item := range candidates {
		score, reasons := s.scoreItem(req, item, queryTokens)
		if score < 52 {
			continue
		}
		results = append(results, domain.SearchResult{
			Item:       item,
			Score:      score,
			Confidence: confidence(score),
			Reasons:    reasons,
		})
	}

	sort.Slice(results, func(i, j int) bool {
		if results[i].Score == results[j].Score {
			return results[i].Item.FoundDate > results[j].Item.FoundDate
		}
		return results[i].Score > results[j].Score
	})
	if len(results) > 5 {
		return results[:5]
	}
	return results
}

func (s *Service) scoreItem(req domain.SearchRequest, item domain.FoundItem, queryTokens map[string]struct{}) (int, []string) {
	score := 0.0
	reasons := make([]string, 0, 5)

	if s.graph != nil {
		if distance, ok := s.graph.Distance(req.Station, item.Station, maxStationHops); ok {
			switch distance {
			case 0:
				score += 28
				reasons = append(reasons, "совпадает станция")
			case 1:
				score += 20
				reasons = append(reasons, "вещь найдена на соседней станции или пересадке")
			case 2:
				score += 12
				reasons = append(reasons, "вещь найдена в пределах двух переходов по схеме метро")
			}
		}
	}

	requestedDate, _ := time.Parse("2006-01-02", req.LostDate)
	itemDate, _ := time.Parse("2006-01-02", item.FoundDate)
	dayGap := int(math.Abs(requestedDate.Sub(itemDate).Hours() / 24))
	switch dayGap {
	case 0:
		score += 18
		reasons = append(reasons, "совпадает дата")
	case 1:
		score += 14
		reasons = append(reasons, "дата отличается на один день")
	case 2:
		score += 9
		reasons = append(reasons, "дата близка к указанной")
	case 3:
		score += 4
	}

	itemText := strings.Join(append([]string{item.Category, item.Color, item.Brand, item.Description}, item.Keywords...), " ")
	itemTokens := tokenSet(itemText)
	if sameCategory(queryTokens, itemTokens) {
		score += 24
		reasons = append(reasons, "совпадает тип вещи")
	}
	if matchedColor(queryTokens, itemTokens) {
		score += 12
		reasons = append(reasons, "совпадает цвет")
	}
	if brandMatched(req.Description, item.Brand) {
		score += 12
		reasons = append(reasons, "совпадает бренд")
	}

	matched, weakMatched := matchedTokens(queryTokens, itemTokens)
	features := meaningfulMatches(matched, weakMatched, item.Brand)
	if len(features) > 0 {
		featureScore := math.Min(float64(len(features))*4, 14)
		score += featureScore
		if len(features) > 4 {
			features = features[:4]
		}
		reasons = append(reasons, "совпадают признаки: "+strings.Join(features, ", "))
	}

	return int(math.Round(math.Min(score, 100))), reasons
}

func confidence(score int) string {
	switch {
	case score >= 76:
		return "высокая"
	case score >= 60:
		return "средняя"
	default:
		return "низкая"
	}
}

func sameCategory(query, item map[string]struct{}) bool {
	for _, group := range categoryGroups {
		queryHas, itemHas := false, false
		for _, word := range group {
			stemmed := stem(word)
			if _, ok := query[stemmed]; ok {
				queryHas = true
			}
			if _, ok := item[stemmed]; ok {
				itemHas = true
			}
		}
		if queryHas && itemHas {
			return true
		}
	}
	return false
}

func matchedColor(query, item map[string]struct{}) bool {
	for token := range query {
		if _, isColor := colorTokens[token]; !isColor {
			continue
		}
		if _, ok := item[token]; ok {
			return true
		}
	}
	return false
}

func brandMatched(description, brand string) bool {
	brand = normalizeText(brand)
	if brand == "" {
		return false
	}
	return strings.Contains(" "+normalizeText(description)+" ", " "+brand+" ")
}

func meaningfulMatches(exact, weak []string, brand string) []string {
	brandToken := stem(normalizeText(brand))
	result := make([]string, 0, len(exact)+len(weak))
	seen := make(map[string]struct{})
	for _, token := range append(exact, weak...) {
		if _, isColor := colorTokens[token]; isColor {
			continue
		}
		if token == brandToken || isCategoryToken(token) || len([]rune(token)) < 3 {
			continue
		}
		if _, exists := seen[token]; exists {
			continue
		}
		seen[token] = struct{}{}
		result = append(result, token)
	}
	sort.Strings(result)
	return result
}

func isCategoryToken(token string) bool {
	for _, group := range categoryGroups {
		for _, word := range group {
			if stem(word) == token {
				return true
			}
		}
	}
	return false
}

func matchedTokens(query, item map[string]struct{}) ([]string, []string) {
	matched := make([]string, 0)
	weak := make([]string, 0)
	for token := range query {
		if _, ok := item[token]; ok {
			matched = append(matched, token)
			continue
		}
		if hasSynonym(token, item) {
			weak = append(weak, token)
		}
	}
	sort.Strings(matched)
	sort.Strings(weak)
	return matched, weak
}

func hasSynonym(token string, item map[string]struct{}) bool {
	for _, group := range categoryGroups {
		inGroup := false
		for _, word := range group {
			if stem(word) == token {
				inGroup = true
				break
			}
		}
		if !inGroup {
			continue
		}
		for _, word := range group {
			if _, ok := item[stem(word)]; ok {
				return true
			}
		}
	}
	return false
}

func tokenSet(text string) map[string]struct{} {
	parts := strings.Fields(tokenPattern.ReplaceAllString(normalizeText(text), " "))
	set := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		part = stem(strings.TrimSpace(part))
		if len([]rune(part)) < 2 {
			continue
		}
		if _, stop := stopWords[part]; stop {
			continue
		}
		set[part] = struct{}{}
	}
	return set
}

func normalizeText(text string) string {
	text = strings.ToLower(strings.TrimSpace(text))
	text = strings.Map(func(r rune) rune {
		if r == 'ё' {
			return 'е'
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsSpace(r) || r == '-' {
			return r
		}
		return ' '
	}, text)
	return strings.Join(strings.Fields(text), " ")
}

func stem(token string) string {
	token = normalizeText(token)
	for _, suffix := range []string{
		"иями", "ями", "ами", "ого", "ему", "ыми", "ими", "ость", "ости", "ение", "ения",
		"ая", "яя", "ый", "ий", "ой", "ое", "ее", "ые", "ие", "ов", "ев", "ам", "ям", "ах", "ях",
		"ы", "и", "а", "я", "у", "ю", "е", "о",
	} {
		if strings.HasSuffix(token, suffix) {
			root := strings.TrimSuffix(token, suffix)
			if len([]rune(root)) >= 3 {
				return root
			}
		}
	}
	return token
}
