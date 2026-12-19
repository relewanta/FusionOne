package admin

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/google/uuid"
)

var promoCodePattern = regexp.MustCompile(`^[A-Z0-9_-]{3,64}$`)

func normalizePromoScope(all bool, ids []string) ([]string, error) {
	if all {
		if len(ids) > 0 {
			return nil, fmt.Errorf("выберите все тарифы или конкретные тарифы, а не оба варианта")
		}
		return []string{}, nil
	}
	if len(ids) == 0 || len(ids) > 100 {
		return nil, fmt.Errorf("выберите хотя бы один тариф для скидки")
	}
	seen := map[string]bool{}
	out := []string{}
	for _, raw := range ids {
		id, err := uuid.Parse(strings.TrimSpace(raw))
		if err != nil || id == uuid.Nil {
			return nil, fmt.Errorf("некорректный тариф промокода")
		}
		if seen[id.String()] {
			return nil, fmt.Errorf("тарифы не должны повторяться")
		}
		seen[id.String()] = true
		out = append(out, id.String())
	}
	sort.Strings(out)
	return out, nil
}
