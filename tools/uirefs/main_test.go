package main

import "testing"

func TestStaticLabelLocations(t *testing.T) {
	list, err := read("x.go", `package main
func (m *menu) open(){
    d:=newSheet("Hồ sơ",nil)
    d.add("Some_24_Line", "Chia sẻ","Đang tải",func(){})
    d.title,d.hint="Tìm kiếm",input
    confirmDanger("Rời nhóm",body,"Rời nhóm",nil,nil)
    // d.add("","comment","",nil)
    d.add("","Xin "+name,"",nil)
    delete(a,"ignored")
    d.remove("Xóa",nil)
}`)
	if err != nil || len(list) != 6 || list[1].Function != "menu.open" || list[1].Line != 4 || list[2].Text != "Tìm kiếm" || list[4].Kind != "button" || list[5].Text != "Xóa" {
		t.Fatalf("%+v %v", list, err)
	}
}

func TestLocalAddIsNotASheet(t *testing.T) {
	rows, err := read("header.go", `package main
func headerActionButtons(){
    add(kind, "outline-search", "Tìm kiếm tin nhắn", true, false)
}
func buildIndex(){add("key", "internal", false)}`)
	if err != nil || len(rows) != 1 || rows[0].Kind != "tooltip" || rows[0].Text != "Tìm kiếm tin nhắn" {
		t.Fatalf("%+v %v", rows, err)
	}
}

func TestTabLabelsIncludeBothLayouts(t *testing.T) {
	rows, err := read("tabs.go", `package main
func conversationTabLabels() (string,string) {
	if split { return "Ưu tiên", "Khác" }
	return "Tất cả", "Chưa đọc"
}
func networkLabels() (string,string) { return "debug", "ignored" }`)
	if err != nil || len(rows) != 4 || rows[0].Kind != "tab" || rows[3].Text != "Chưa đọc" {
		t.Fatalf("%+v %v", rows, err)
	}
}
