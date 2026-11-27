package sqldb

// 语句预检：复刻 MyGo 插件「一次只执行一条语句、不允许事务控制 / ATTACH / VACUUM INTO」的约束。
// modernc 的 Exec 会把整段 SQL 里的多条语句全部执行，而 SQLite 自身的 prepare 只吃第一条，
// 所以这里用一个极简词法扫描（跳过注释与引号串）判定「有没有第二条语句」，不做任何 SQL 解析。
// Statement pre-check: one statement per call; no transaction control, ATTACH or VACUUM INTO.

import (
	"errors"
	"math"
	"strings"
	"unicode/utf8"
)

// stmtInfo 是预检顺带得到的语句信息。
type stmtInfo struct {
	// dml 为真表示这是 INSERT / UPDATE / DELETE / REPLACE（含 WITH … 的写法），Result.Changes 才有意义。
	dml bool
}

// 事务控制与跨库语句：必须走 Transaction 或专用路径。
var forbiddenFirstWords = map[string]string{
	"BEGIN":     "transaction control",
	"COMMIT":    "transaction control",
	"END":       "transaction control",
	"ROLLBACK":  "transaction control",
	"SAVEPOINT": "transaction control",
	"RELEASE":   "transaction control",
	"ATTACH":    "ATTACH",
	"DETACH":    "DETACH",
}

func inspectSQL(sql string) (stmtInfo, error) {
	if len(sql) > math.MaxInt32-1 || strings.IndexByte(sql, 0) >= 0 || !utf8.ValidString(sql) {
		return stmtInfo{}, errors.New("sqlite: SQL must be UTF-8 without NUL and fit in a C int")
	}
	var (
		first, second, third string
		nWords               int
		hasDML, hasInto      bool
		trigger              bool // CREATE [TEMP] TRIGGER：触发器体内的 ';' 不结束语句
		caseDepth            int
		last                 string // 上一个记号（仅关键字有值），用来识别触发器末尾的 END
		ended                bool   // 第一条语句已经以 ';' 结束
	)
	n := len(sql)
	for i := 0; i < n; {
		c := sql[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			i++
		case c == '-' && i+1 < n && sql[i+1] == '-':
			for i < n && sql[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && sql[i+1] == '*':
			end := strings.Index(sql[i+2:], "*/")
			if end < 0 {
				i = n
			} else {
				i += 2 + end + 2
			}
		case c == ';':
			if !trigger || (last == "END" && caseDepth == 0) {
				ended = true
			}
			last = ""
			i++
		default:
			if ended {
				return stmtInfo{}, errors.New("sqlite: exactly one SQL statement is allowed")
			}
			switch {
			case c == '\'' || c == '"' || c == '`':
				i = skipQuoted(sql, i, c)
				last = ""
			case c == '[':
				if end := strings.IndexByte(sql[i:], ']'); end < 0 {
					i = n
				} else {
					i += end + 1
				}
				last = ""
			case isWordStart(c):
				j := i + 1
				for j < n && isWordPart(sql[j]) {
					j++
				}
				w := strings.ToUpper(sql[i:j])
				i = j
				switch nWords {
				case 0:
					first = w
				case 1:
					second = w
				case 2:
					third = w
				}
				nWords++
				switch w {
				case "INSERT", "UPDATE", "DELETE", "REPLACE":
					hasDML = true
				case "INTO":
					hasInto = true
				case "CASE":
					caseDepth++
				case "END":
					if caseDepth > 0 {
						caseDepth--
						last = ""
						continue
					}
				}
				if nWords == 3 && first == "CREATE" && (second == "TRIGGER" || ((second == "TEMP" || second == "TEMPORARY") && third == "TRIGGER")) {
					trigger = true
				}
				last = w
			default: // 数字、运算符、括号等
				j := i + 1
				for j < n && isWordPart(sql[j]) && isWordPart(c) {
					j++
				}
				i = j
				last = ""
			}
		}
	}
	if nWords == 0 {
		return stmtInfo{}, errors.New("sqlite: SQL statement is empty")
	}
	if what, bad := forbiddenFirstWords[first]; bad {
		return stmtInfo{}, errors.New("sqlite: " + what + " is not allowed here; use Transaction for groups of statements")
	}
	if first == "VACUUM" && hasInto {
		return stmtInfo{}, errors.New("sqlite: VACUUM INTO is not allowed")
	}
	dml := first == "INSERT" || first == "UPDATE" || first == "DELETE" || first == "REPLACE" || (first == "WITH" && hasDML)
	return stmtInfo{dml: dml}, nil
}

// skipQuoted 跳过以 quote 开头的引号串（引号写两遍表示转义），返回串后的下标；未闭合则到末尾。
func skipQuoted(sql string, i int, quote byte) int {
	for j := i + 1; j < len(sql); j++ {
		if sql[j] != quote {
			continue
		}
		if j+1 < len(sql) && sql[j+1] == quote {
			j++
			continue
		}
		return j + 1
	}
	return len(sql)
}

func isWordStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func isWordPart(c byte) bool { return isWordStart(c) || (c >= '0' && c <= '9') || c == '$' }
