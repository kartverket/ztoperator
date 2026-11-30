package authrules

// ClaimPath splits a condition claim into the path of nested claims, the way Istio parses the key
// request.auth.claims[<claim>] (extractNameInNestedBrackets in pilot/pkg/security/authz/model): "realm_access][roles"
// becomes ["realm_access", "roles"]. If the brackets are not balanced, such as in "a[b" or "a]b", the whole claim
// is one literal key.
func ClaimPath(claim string) []string {
	key := "[" + claim + "]"
	var path []string
	for begin := 0; begin < len(key); {
		end := closingBracket(key, begin)
		if end == -1 {
			return []string{claim}
		}
		path = append(path, key[begin+1:end])
		begin = end + 1
	}
	return path
}

// closingBracket returns the index of the "]" closing the "[" at begin, or -1 if there is no such "[" or
// another "[" comes first.
func closingBracket(key string, begin int) int {
	if key[begin] != '[' {
		return -1
	}
	for i := begin + 1; i < len(key); i++ {
		switch key[i] {
		case '[':
			return -1
		case ']':
			return i
		}
	}
	return -1
}
