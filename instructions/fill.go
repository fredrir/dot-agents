package instructions

import (
	"fmt"
	"strings"
)

func Fill(text string, values ...any) string {
	pairs := make([]string, 0, len(values))
	for i := 0; i < len(values); i += 2 {
		pairs = append(pairs, fmt.Sprintf("{%s}", values[i]), fmt.Sprint(values[i+1]))
	}
	return strings.NewReplacer(pairs...).Replace(text)
}
