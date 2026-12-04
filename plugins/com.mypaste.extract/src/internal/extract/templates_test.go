package extract

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func validTemplate() Template {
	return Template{
		ID:   "order",
		Name: "订单",
		Fields: []Field{
			{Name: "订单号", Pattern: `订单号[：:\s]*([A-Z]{2}[0-9]{6})`},
		},
	}
}

func TestValidateTemplatesNormalizes(t *testing.T) {
	template := validTemplate()
	template.ID = " Order "
	template.Name = " 订单 "
	template.Fields[0].Name = " 订单号 "
	stored, err := ValidateTemplates([]Template{template})
	if err != nil {
		t.Fatalf("valid template refused: %v", err)
	}
	if stored[0].ID != "order" || stored[0].Name != "订单" || stored[0].Fields[0].Name != "订单号" {
		t.Fatalf("stored = %+v", stored[0])
	}
}

func TestValidateTemplatesRefusesDuplicates(t *testing.T) {
	first := validTemplate()
	second := validTemplate()
	second.Name = "另一个"
	if _, err := ValidateTemplates([]Template{first, second}); err == nil ||
		!strings.Contains(err.Error(), "模板 ID 重复") {
		t.Fatalf("duplicate id error = %v", err)
	}
	second = validTemplate()
	second.ID = "other"
	if _, err := ValidateTemplates([]Template{first, second}); err == nil ||
		!strings.Contains(err.Error(), "模板名称重复") {
		t.Fatalf("duplicate name error = %v", err)
	}
	doubled := validTemplate()
	doubled.Fields = append(doubled.Fields, Field{Name: "订单号", Pattern: `x`})
	if _, err := ValidateTemplates([]Template{doubled}); err == nil ||
		!strings.Contains(err.Error(), "字段名称重复") {
		t.Fatalf("duplicate field name error = %v", err)
	}
}

func TestValidateTemplatesRefusesABrokenPattern(t *testing.T) {
	template := validTemplate()
	template.Fields[0].Pattern = "(["
	_, err := ValidateTemplates([]Template{template})
	if err == nil || !strings.Contains(err.Error(), "正则表达式无效") {
		t.Fatalf("error = %v", err)
	}
}

func TestValidateTemplatesRefusesABuiltInGroupID(t *testing.T) {
	for _, id := range []string{"contact", "address", "account", "network", "time", "code"} {
		template := validTemplate()
		template.ID = id
		_, err := ValidateTemplates([]Template{template})
		if err == nil || !strings.Contains(err.Error(), "内置分组名") {
			t.Fatalf("%s: error = %v", id, err)
		}
	}
}

func TestValidateTemplatesBounds(t *testing.T) {
	tooMany := make([]Template, 0, MaxTemplates+1)
	for index := 0; index <= MaxTemplates; index++ {
		template := validTemplate()
		template.ID = "t" + string(rune('a'+index))
		template.Name = template.ID
		tooMany = append(tooMany, template)
	}
	if _, err := ValidateTemplates(tooMany); err == nil ||
		!strings.Contains(err.Error(), "最多保存") {
		t.Fatalf("template count error = %v", err)
	}

	tooManyFields := validTemplate()
	for index := 0; index <= MaxFieldsPerTemplate; index++ {
		tooManyFields.Fields = append(tooManyFields.Fields, Field{
			Name:    "字段" + string(rune('a'+index)),
			Pattern: `x[0-9]`,
		})
	}
	if _, err := ValidateTemplates([]Template{tooManyFields}); err == nil ||
		!strings.Contains(err.Error(), "最多 12 个字段") {
		t.Fatalf("field count error = %v", err)
	}

	empty := validTemplate()
	empty.Fields = nil
	if _, err := ValidateTemplates([]Template{empty}); err == nil ||
		!strings.Contains(err.Error(), "还没有字段") {
		t.Fatalf("empty template error = %v", err)
	}

	longName := validTemplate()
	longName.Name = strings.Repeat("长", maxTemplateName+1)
	if _, err := ValidateTemplates([]Template{longName}); err == nil ||
		!strings.Contains(err.Error(), "模板名称最多") {
		t.Fatalf("long name error = %v", err)
	}

	longPattern := validTemplate()
	longPattern.Fields[0].Pattern = strings.Repeat("a", maxFieldPattern+1)
	if _, err := ValidateTemplates([]Template{longPattern}); err == nil ||
		!strings.Contains(err.Error(), "正则表达式最多") {
		t.Fatalf("long pattern error = %v", err)
	}
}

func TestTemplateFieldID(t *testing.T) {
	if got := templateFieldID("order", 2); got != "t:order:2" {
		t.Fatalf("templateFieldID = %q", got)
	}
}

func TestFieldTrimsItsSpan(t *testing.T) {
	result := Scan("好：  yes  ", []Template{{
		ID:     "trim",
		Name:   "裁剪",
		Fields: []Field{{Name: "值", Pattern: `好[：:]([^\n]+)`}},
	}})
	if len(result.Matches) != 1 {
		t.Fatalf("matches = %+v", result.Matches)
	}
	match := result.Matches[0]
	if match.Value != "yes" {
		t.Fatalf("value = %q", match.Value)
	}
	units := utf16.Encode([]rune("好：  yes"))
	if got := string(utf16.Decode(units[match.Start:match.End])); got != "yes" {
		t.Fatalf("span = %q, want the trimmed value", got)
	}
}
