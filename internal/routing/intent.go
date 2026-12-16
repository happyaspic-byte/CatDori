package routing

import (
	"regexp"
	"strings"
	"unicode"
)

func Roles() []string {
	return []string{"lead", "architect", "planner", "researcher", "backend", "frontend", "worker", "reviewer", "tester", "documentation"}
}

func Kinds() []string {
	return []string{"question", "edit", "development", "refactor", "analysis", "migration", "performance", "test", "review", "autonomous"}
}

// Match English words/phrases, not substrings of identifiers ("port" in
// "import", "review" in "preview"). Korean terms accept attached particles.
type intent struct {
	raw, words string
}

func parseIntent(prompt string) intent {
	text := strings.ToLower(strings.TrimSpace(prompt))
	words := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	return intent{text, " " + strings.Join(words, " ") + " "}
}

func (i intent) has(phrases ...string) bool {
	for _, term := range phrases {
		if term[0] >= 128 {
			if strings.Contains(i.raw, term) {
				return true
			}
		} else if strings.Contains(i.words, " "+term+" ") {
			return true
		}
	}
	return false
}

var (
	questionStart = regexp.MustCompile(`^\s*(what|where|why|who|when|which|how (to|do|does|can|is|are|would|could)|explain|describe|tell me|summarize|hello|hi|hey)\b`)
	fileName      = regexp.MustCompile(`[\p{L}\p{N}_-]+\.(?:go|tsx?|jsx?|py|rb|rs|java|kt|cpp|c|h|cs|swift|php|sh|md|txt|html|css|toml|json|ya?ml|sql|vue|svelte)\b`)
	translation   = regexp.MustCompile(`\b(port|rewrite|convert|translate)\b.{1,100}\b(from|to|into|in)\b`)
)

func (i intent) readOnly() bool {
	return i.has("read only", "do not edit", "no changes", "no edits", "without changing", "읽기 전용", "수정 없이", "변경 없이", "분석만")
}

func (i intent) kind() string {
	switch {
	case i.has("code review", "review", "inspect diff", "리뷰", "코드 검토", "코드 검수"):
		return "review"
	case i.readOnly():
		return "analysis"
	case questionStart.MatchString(i.raw) || i.has("무엇", "어떻게", "왜 ", "설명해", "알려줘", "안녕"):
		return "question"
	case i.has("autonomous", "long running", "end to end project", "full project", "all phases", "장기 자율", "자율 개발", "단계별 개발", "전체 프로젝트 구현"):
		return "autonomous"
	case i.has("migrate", "migration", "마이그레이션", "언어 전환", "포팅", "이식해") || translation.MatchString(i.raw):
		return "migration"
	case i.has("optimize", "optimise", "optimization", "benchmark", "performance", "latency", "throughput", "최적화", "성능", "벤치마크"):
		return "performance"
	case i.has("refactor", "refactoring", "restructure", "리팩터", "리팩토", "재설계"):
		return "refactor"
	case i.has("analyze", "analyse", "analysis", "investigate", "research", "map dependencies", "project structure", "architecture overview", "분석", "구조 파악", "구조 조사", "조사해"):
		return "analysis"
	case i.has("single file", "one file", "typo", "fix spelling", "오타", "한 파일", "단일 파일", "파일 하나"):
		return "edit"
	case i.has("edit", "fix", "update", "change", "modify", "고쳐", "변경", "수정") && len(fileName.FindAllStringIndex(i.raw, 2)) == 1:
		return "edit"
	case i.has("test", "tests", "testing", "coverage", "regression", "테스트", "회귀 검사", "커버리지"):
		return "test"
	case strings.HasSuffix(i.raw, "?") && !i.has("add", "build", "change", "create", "edit", "fix", "implement", "make", "update", "구현", "추가", "수정", "변경"):
		return "question"
	default:
		return "development"
	}
}

func (i intent) developer() string {
	front := i.has("frontend", "front end", "ui", "css", "react", "dashboard", "프론트", "화면", "대시보드")
	back := i.has("backend", "back end", "api", "database", "server", "sqlite", "백엔드", "서버", "데이터베이스")
	switch {
	case i.has("readme", "docs", "documentation", "changelog", "문서", "가이드") && !i.has("implement", "구현"):
		return "documentation"
	case front && !back:
		return "frontend"
	case back && !front:
		return "backend"
	default:
		return "worker"
	}
}
