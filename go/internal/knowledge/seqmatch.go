package knowledge

// seqMatchRatio — difflib.SequenceMatcher(None, a, b).ratio(): 2*M/T, где M — суммарная
// длина совпадающих блоков (рекурсивный алгоритм наибольшего общего блока без junk/
// autojunk — для коротких подписей партий autojunk в CPython не включается, т.к. требует
// len(b) >= 200), T — суммарная длина строк. Используется knowledge.instrument_of_label
// для нечёткого сравнения подписи партии с её известными названиями.
func seqMatchRatio(a, b string) float64 {
	ar, br := []rune(a), []rune(b)
	total := len(ar) + len(br)
	if total == 0 {
		return 1.0
	}
	m := matchLength(ar, br)
	return 2.0 * float64(m) / float64(total)
}

// matchLength — difflib.SequenceMatcher.get_matching_blocks(): сумма длин блоков,
// найденных рекурсивным разбиением вокруг наибольшего общего блока.
func matchLength(a, b []rune) int {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	i, j, k := findLongestMatch(a, b)
	if k == 0 {
		return 0
	}
	return k + matchLength(a[:i], b[:j]) + matchLength(a[i+k:], b[j+k:])
}

// findLongestMatch — difflib.SequenceMatcher.find_longest_match (вариант без isjunk):
// самый длинный общий подотрезок a и b; при равенстве длины — самый ранний по a, затем по b.
func findLongestMatch(a, b []rune) (besti, bestj, bestsize int) {
	b2j := map[rune][]int{}
	for j, ch := range b {
		b2j[ch] = append(b2j[ch], j)
	}
	j2len := map[int]int{}
	for i, ch := range a {
		newj2len := map[int]int{}
		for _, j := range b2j[ch] {
			k := j2len[j-1] + 1
			newj2len[j] = k
			if k > bestsize {
				besti, bestj, bestsize = i-k+1, j-k+1, k
			}
		}
		j2len = newj2len
	}
	return
}
