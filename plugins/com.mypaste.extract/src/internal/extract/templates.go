// Custom templates: the reader's own rules, stored beside the built-ins.
//
// A template is a name and a list of fields; each field is a name and one
// regular expression. A field's first capture group, when the expression has
// one, is the value it contributes; otherwise the whole match does. The rules
// are validated once when the page saves them and compiled again on every
// scan, so a stored template can never widen what the engine accepts.
package extract

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxTemplates         = 20
	MaxFieldsPerTemplate = 12
	maxTemplateName      = 24
	maxFieldPattern      = 512
)

// Field is one value a template extracts.
type Field struct {
	Name    string `json:"name"`
	Pattern string `json:"pattern"`
}

// Template is one named group of fields.
type Template struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Fields []Field `json:"fields"`
}

var templateIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// ValidateTemplates normalizes and checks a whole template list. The page
// sends the list it wants stored; an error here is what the reader sees in
// the editor, so every message names the template and field it is about.
func ValidateTemplates(templates []Template) ([]Template, error) {
	if len(templates) > MaxTemplates {
		return nil, fmt.Errorf("最多保存 %d 个自定义模板", MaxTemplates)
	}
	seenID := make(map[string]bool, len(templates))
	seenName := make(map[string]bool, len(templates))
	normalized := make([]Template, 0, len(templates))
	for index, template := range templates {
		id := strings.ToLower(strings.TrimSpace(template.ID))
		if !templateIDPattern.MatchString(id) {
			return nil, fmt.Errorf("第 %d 个模板的 ID 无效", index+1)
		}
		if seenID[id] {
			return nil, fmt.Errorf("模板 ID 重复：%s", id)
		}
		if reservedGroup(id) {
			// A template is a group of its own; reusing a built-in group's id
			// would merge the two in every answer the page draws.
			return nil, fmt.Errorf("模板 ID 不能使用内置分组名：%s", id)
		}
		seenID[id] = true
		name := strings.TrimSpace(template.Name)
		if name == "" {
			return nil, fmt.Errorf("第 %d 个模板缺少名称", index+1)
		}
		if utf8.RuneCountInString(name) > maxTemplateName {
			return nil, fmt.Errorf("模板名称最多 %d 个字：%s", maxTemplateName, name)
		}
		if seenName[name] {
			return nil, fmt.Errorf("模板名称重复：%s", name)
		}
		seenName[name] = true
		if len(template.Fields) == 0 {
			return nil, fmt.Errorf("模板「%s」还没有字段", name)
		}
		if len(template.Fields) > MaxFieldsPerTemplate {
			return nil, fmt.Errorf("模板「%s」最多 %d 个字段", name, MaxFieldsPerTemplate)
		}
		fields := make([]Field, 0, len(template.Fields))
		seenField := make(map[string]bool, len(template.Fields))
		for fieldIndex, field := range template.Fields {
			fieldName := strings.TrimSpace(field.Name)
			if fieldName == "" {
				return nil, fmt.Errorf("模板「%s」第 %d 个字段缺少名称", name, fieldIndex+1)
			}
			if utf8.RuneCountInString(fieldName) > maxTemplateName {
				return nil, fmt.Errorf("字段名称最多 %d 个字：%s", maxTemplateName, fieldName)
			}
			if seenField[fieldName] {
				return nil, fmt.Errorf("模板「%s」的字段名称重复：%s", name, fieldName)
			}
			seenField[fieldName] = true
			pattern := strings.TrimSpace(field.Pattern)
			if pattern == "" {
				return nil, fmt.Errorf("模板「%s」的字段「%s」缺少正则表达式", name, fieldName)
			}
			if len(pattern) > maxFieldPattern {
				return nil, fmt.Errorf("字段「%s」的正则表达式最多 %d 字节", fieldName, maxFieldPattern)
			}
			if _, err := regexp.Compile(pattern); err != nil {
				return nil, fmt.Errorf("字段「%s」的正则表达式无效：%v", fieldName, err)
			}
			fields = append(fields, Field{Name: fieldName, Pattern: pattern})
		}
		normalized = append(normalized, Template{ID: id, Name: name, Fields: fields})
	}
	return normalized, nil
}

// compiledField is one validated field ready to scan.
type compiledField struct {
	Name    string
	pattern *regexp.Regexp
	accept  func(s *scanner, match []int) ([]int, string, bool)
}

// compileTemplate compiles every field of one stored template. The scan path
// calls it so a template that somehow reached storage unvalidated still
// cannot break a scan: its bad fields are dropped.
func compileTemplate(template Template) ([]compiledField, error) {
	if len(template.Fields) == 0 {
		return nil, errors.New("模板没有字段")
	}
	fields := make([]compiledField, 0, len(template.Fields))
	for _, field := range template.Fields {
		pattern, err := regexp.Compile(field.Pattern)
		if err != nil {
			continue
		}
		fields = append(fields, compiledField{
			Name:    field.Name,
			pattern: pattern,
			accept:  acceptField,
		})
	}
	if len(fields) == 0 {
		return nil, errors.New("模板没有可用的字段")
	}
	return fields, nil
}

// acceptField keeps the first capture group when the expression has one, so a
// pattern can anchor on a keyword and hand over only the value.
func acceptField(s *scanner, match []int) ([]int, string, bool) {
	span := match[0:2]
	if len(match) >= 4 && match[2] >= 0 {
		span = match[2:4]
	}
	if span[0] == span[1] {
		return nil, "", false
	}
	raw := s.text[span[0]:span[1]]
	lead := len(raw) - len(strings.TrimLeftFunc(raw, unicode.IsSpace))
	trail := len(raw) - len(strings.TrimRightFunc(raw, unicode.IsSpace))
	if lead+trail >= len(raw) {
		return nil, "", false
	}
	return s.byteSpan(span[0]+lead, span[1]-trail), raw[lead : len(raw)-trail], true
}

// reservedGroup reports whether id names one of the built-in groups.
func reservedGroup(id string) bool {
	for _, group := range builtinGroups {
		if group.ID == id {
			return true
		}
	}
	return false
}

// templateFieldID is the rule id a page sees for one template field.
func templateFieldID(templateID string, index int) string {
	return fmt.Sprintf("t:%s:%d", templateID, index)
}
