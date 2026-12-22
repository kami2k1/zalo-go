"""Regenerate or validate the offline release report from the checked measurement logs."""
from pathlib import Path
import argparse
import re

DEFAULT_DOCS = Path(__file__).resolve().parents[1] / "docs"

DRIVER_LABELS = {
    "direct3d11": "Direct3D 11",
    "opengl": "OpenGL",
    "vulkan": "Vulkan",
    "metal": "Metal",
}


def read(docs: Path, name: str) -> str:
    return (docs / name).read_text(encoding="utf-8-sig").replace("\r", "")


def decimal(n, digits=2):
    return f"{float(n):.{digits}f}".replace(".", ",")


def number(n):
    return f"{int(n):,}".replace(",", ".")


def mb(n):
    return decimal(int(n) / 1_000_000)


def parse(log: str):
    rows = []
    for part in re.split(r"(?m)^driver=", log.split("Linux tests")[0])[1:]:
        v = dict(re.findall(r"([a-z_]+)=([\d.]+)", part))
        assert v["groups"] == "2000" and v["dispatched"] == v["accepted"]
        assert v["duplicates"] == v["rejected"] == "0"
        if "archive_rows" in v:
            assert "archive=flushed" in part and v["archive_rows"] == v["accepted"]
        final = re.search(r"(?m)^complete,(.*)$", part)[1]
        before = re.search(r"(?m)^before_flush,(.*)$", part)
        burst = re.search(r"(?m)^burst,(.*)$", part)
        driver_match = re.match(r"([^,\s]+)", part)
        v["driver"] = driver_match[1] if driver_match else "software"
        build_match = re.search(r"(?m)^build=([^\s]+)", part)
        v["build"] = build_match[1] if build_match else ""
        go_match = re.search(r"\bgo=go([^\s]+)", part)
        v["go"] = go_match[1] if go_match else ""
        v["hot"] = "hot=true" in part
        v["gpu"] = "accelerated=true" in part
        v["size"] = re.search(r"size=(\d+x\d+)", part)[1].replace("x", " × ")
        v["end"] = final
        v["observation"] = before[1] if before else (burst[1] if burst else final)
        if "flush_wait" not in v:
            v["flush_wait"] = f"{max(0.0, float(v['wall']) - float(v['elapsed'])):.3f}"
        if "RSS=" not in final:
            v["peak"] = mb(final.split(",")[3])
            v["private"] = mb(v["observation"].split(",")[0])
            v["commit"] = mb(v["observation"].split(",")[2])
        else:
            v["peak"] = mb(final.split("maxrss=")[1])
        rows.append(v)
    return rows


def scenario(row):
    text = number(row["accepted"]) + " tin"
    if row["hot"]:
        text += ", 90% vào một nhóm"
    if int(row["rate"]) > 0:
        text += ", đặt " + number(row["rate"]) + "/giây"
    if row["gpu"]:
        text += ", " + DRIVER_LABELS.get(row["driver"], row["driver"])
    if "archive_rows" in row:
        text += ", bật lưu"
    if row["size"] != "1000 × 720":
        text += ", " + row["size"]
    return text


def test_count(log: str) -> int:
    assert not re.search(r"(?m)^--- FAIL:|^FAIL$|^panic:", log)
    assert re.search(r"(?m)^PASS$", log)
    return len(re.findall(r"(?m)^--- PASS:", log))


def build_report(docs: Path, date_str: str) -> str:
    win = parse(read(docs, "load-windows.txt"))
    repeat = parse(read(docs, "load-windows-repeat.txt"))
    linux_log = read(docs, "load-linux.txt")
    linux = parse(linux_log)
    assert (len(win), len(repeat), len(linux)) == (7, 2, 6)
    assert win[2]["gpu"] and win[5]["hot"] and repeat[1]["hot"]
    assert "DISPLAY DRIVER x11" in linux_log and "DONE" in linux_log
    w, w2, l = win[4], repeat[0], linux[-1]
    assert w["archive_rows"] == w2["archive_rows"] == l["archive_rows"] == "20000"
    n_win = test_count(read(docs, "ui-test-windows.txt"))
    n_repeat = test_count(read(docs, "ui-test-windows-repeat.txt"))
    n_linux = test_count(linux_log)
    assert n_repeat == 3 * n_win

    go_ver = next((r["go"] for r in (*win, *repeat, *linux) if r["go"]), "1.27.1")
    build_ids = sorted({r["build"] for r in (*win, *repeat, *linux) if r["build"]})
    build_note = f" · Bản dựng {', '.join(build_ids)}" if build_ids else ""
    gpu_label = DRIVER_LABELS.get(win[2]["driver"], win[2]["driver"])

    win_table = []
    for i, v in enumerate(win + repeat):
        label = scenario(v) + (", đo lại" if i >= 7 else "")
        win_table.append(f'| {label} | {number(v["throughput"])} | {v["peak"]} | {v["private"]} | {v["commit"]} | {decimal(v["cpu_one_core"])}% |')

    linux_table = []
    for v in linux:
        stages = [("Kết thúc", v["end"])]
        if "archive_rows" in v:
            stages.insert(0, ("Trước khi ghi xong", v["observation"]))
        for j, (stage, raw) in enumerate(stages):
            label = scenario(v) if j == 0 else "Cùng lượt trên"
            mem = " | ".join(mb(cell.split("=")[-1]) for cell in raw.split(","))
            linux_table.append(f'| {label} | {stage} | {number(v["throughput"])} | {mem} | {decimal(v["cpu_one_core"])}% |')

    return f"""# Kiểm thử Zalo Go trên Windows và Linux

Ngày {date_str} · x86-64 · Go {go_ver} · SDL2{build_note} · [Hướng dẫn chạy](../README.md)

## Kết quả chính

Với 2.000 nhóm trong cửa sổ 1000 × 720 và mức phát đặt trước là 2.000 tin văn bản mỗi giây, cả hai bản nhận và lưu đủ 20.000 bản ghi mã hóa. Windows đạt {number(w['throughput'])} và {number(w2['throughput'])} tin/giây, working set đỉnh **{w['peak']} MB và {w2['peak']} MB**. Máy ảo Linux đạt **{number(l['throughput'])} tin/giây**, với maxrss **{l['peak']} MB**.

**Chưa thể cam kết luôn dưới 50 MB.** {gpu_label} trên Windows đạt {win[2]['peak']} MB. Private commit của Windows khi bật lưu là {w['commit']} và {w2['commit']} MB. Các lượt chỉ đo tiến trình nhận tin mô phỏng. Chưa tính mạng thật, ảnh đại diện, tệp đính kèm hay các tiến trình FFmpeg và FFplay khi gọi. Chưa so sánh trực tiếp với Zalo PC trên cùng tài khoản.

## Cách đo

- Sự kiện đi qua bộ điều phối của zalo-api, bộ đệm hội thoại, cửa sổ SDL và tùy chọn ghi SQLite mã hóa. Bộ đệm RAM giữ khoảng 2 MiB tin gần nhất. Các kịch bản bật lưu kiểm tra số hàng trong SQLite sau khi ghi xong. Mọi lượt đều có `duplicates=0` và `rejected=0`.
- Một MB bằng 1.000.000 byte. Windows báo working set cao nhất. RAM riêng và private commit lấy tại `before_flush` nếu bật lưu hoặc `complete` nếu chỉ dùng RAM. Private commit là bộ nhớ riêng hệ điều hành cam kết cấp cho tiến trình. Không ép thu hồi working set để đo.
- CPU tính bằng thời gian CPU của tiến trình chia cho thời gian thực. 100% tương ứng một lõi. Tốc độ nhận tính đến khi bộ điều phối xử lý xong. Tổng thời gian bao gồm chờ ghi hết dữ liệu. Lượt không ghi tốc độ đặt trước phát nhanh nhất có thể.
- Trên Windows, `dist/measure.exe` dùng cùng mã nguồn và tùy chọn tối ưu như ZaloGo.exe, có cửa sổ đo ẩn và in số liệu ra console. Ảnh tạo từ giao diện mẫu và các bài thử SDL. Các lượt đo Windows chạy sau khi máy ảo đã tắt.
- Linux chạy tệp thực thi có cùng SHA-256 với tệp trong gói phát hành, trên máy ảo QEMU TCG hai CPU ảo, X11/Xvfb, SDL software và không có mạng. Chưa thử GPU Linux hoặc máy Linux vật lý.

## Windows

Cửa sổ mặc định 1000 × 720, vẽ bằng CPU trừ khi ghi rõ. [Nhật ký](load-windows.txt) · [Lượt đo lại](load-windows-repeat.txt)

| Tải trên 2.000 nhóm | Tin/giây thực tế | RAM đỉnh (MB) | RAM riêng (MB) | Private commit (MB) | CPU một lõi |
| --- | ---: | ---: | ---: | ---: | ---: |
{chr(10).join(win_table)}

Ở lượt bật lưu 20.000 tin, ứng dụng nhận xong sau {decimal(w['elapsed'],3)} giây và ghi xong sau {decimal(w['wall'],3)} giây (chờ ghi {decimal(w['flush_wait'],3)} giây). Khi dồn 90% trong 100.000 tin vào một nhóm, hai lượt đạt {number(win[5]['throughput'])} và {number(repeat[1]['throughput'])} tin/giây so với mục tiêu 10.000 tin/giây.

## Linux

RSS và PSS đọc từ `/proc/self/smaps_rollup`. PSS phân bổ bộ nhớ dùng chung theo số tiến trình sử dụng. Cột maxrss lấy từ `getrusage`, có thể chênh nhẹ với RSS vì hai bộ đếm được cập nhật riêng. CPU và tốc độ tính cho cả lượt. [Nhật ký và kiểm thử Linux](load-linux.txt)

| Tải trên 2.000 nhóm | Thời điểm | Tin/giây | RSS (MB) | PSS (MB) | RAM riêng (MB) | maxrss (MB) | CPU một lõi |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
{chr(10).join(linux_table)}

Với 20.000 tin và bật lưu, máy ảo nhận xong sau {decimal(l['elapsed'],3)} giây và ghi xong sau {decimal(l['wall'],3)} giây (chờ ghi {decimal(l['flush_wait'],3)} giây). Không dùng tốc độ máy ảo để dự báo hiệu năng máy thật.

## Kiểm tra chức năng

- Ứng dụng và thư viện qua `go test ./...`, `go vet ./...` và `go mod verify`. Ứng dụng qua `GOOS=linux go vet ./...`. Gói ứng dụng chính có {n_win} bài đạt trên Windows và {n_linux} trên Linux. Windows chạy thêm {n_repeat} lượt kiểm thử đạt trong ba lần xáo trộn. Tiện ích tạo ảnh thu nhỏ được bỏ qua trên cả hai máy. Linux thiếu FFmpeg và FFplay nên bỏ qua ba bài đa phương tiện. Chưa chạy `-race` cho bản này. [Nhật ký Windows](ui-test-windows.txt) · [Ba lượt xáo trộn](ui-test-windows-repeat.txt)
- Bài thử nhập liệu gồm ký tự tiếng Việt tách dấu, emoji ghép, chọn chữ, con trỏ, xuống dòng, hoàn tác, clipboard giả, định dạng, tên người được nhắc và mức ưu tiên. Kiểm tra chuyển hội thoại, mở lại SQLite và khôi phục khi gửi lỗi trong lúc soạn tiếp.
- Bài thử tìm kiếm gồm chuyển trang trong 1.027 tin có trùng thời điểm, tìm hai chiều trên 600 tin mã hóa, tìm không dấu trong nhiều hội thoại, quay lại đoạn chat và kiểm tra tin đã thu hồi. Mỗi trang kết quả toàn cục giữ tối đa 50 đoạn trích. Khung cuộn lịch sử giữ tối đa 128 tin.
- Kiểm tra tiếp tục đồng bộ sau khi đóng, phân tách giữa tài khoản và nhóm, hủy tác vụ, từ chối con trỏ lặp, hoàn tác cả giao dịch nếu không lưu được vị trí tải tiếp. Mô phỏng sự kiện sau biên nhận, tin tự xóa và tin mã hóa đầu cuối. Kiểm tra menu chuột phải, chọn tin ghim thứ 49, chuyển tiếp giữa 2.000 hội thoại, hạn tắt thông báo và phản hồi cũ.
- Bài thử dữ liệu mẫu và HTTP giả kiểm tra danh bạ, nhóm, thêm thành viên, hồ sơ, phân quyền, danh thiếp, nhắc tên, nhãn, sticker, bình chọn, ghi chú, trạng thái đang nhập, đã xem, lưu tệp và giới hạn chuyển hướng. Chưa xác nhận máy chủ thật chấp nhận mọi yêu cầu.
- Windows tạo âm thanh và video tổng hợp, kiểm tra giải mã Opus, H.264, AAC và phát bằng FFplay với thiết bị giả. Giao diện mô phỏng gọi, tắt micrô, tạm dừng video, thu nhỏ và kết thúc. Kiểm tra cuộc gọi đến không tự trả lời. Không mở thiết bị thật và không gọi tới tài khoản khác.
- Module signal đã qua các bài thử cục bộ và kiểm tra bằng `go vet`. Chưa kiểm tra khả năng trao đổi tin mã hóa với máy chủ Zalo thật.
- Gói Windows và Linux được đối chiếu từng tệp với thư mục phát hành. Không đóng gói phiên hay lịch sử. [SHA-256](../dist/SHA256SUMS.txt)

## Hình ảnh và giới hạn

[Đăng nhập với QR mẫu](sample-login.png) · [Chat cá nhân](sample-chat.png) · [Soạn tin](sample-editor.png) · [Menu chuột phải](sample-menu.png) · [Chat nhóm](sample-group.png) · [Tạo nhóm](sample-create.png) · [Thành viên](sample-members.png) · [Tiếng Việt và emoji](sample-fonts.png) · [Giao diện tối](sample-dark.png)

[Quản lý nhóm](sample-management.png) · [Mở quyền thành viên](sample-permissions.png) · [Bình chọn](sample-poll.png) · [Chụp vùng chat](sample-crop.png) · [Nhắc tên](sample-mention.png) · [Định dạng](sample-format.png) · [Sticker](sample-stickers.png) · [Gọi thử](sample-call.png) · [Tìm mọi hội thoại](sample-all-search.png)

[Kết quả kiểm tra tài nguyên](assets-verified.txt) đối chiếu trực tiếp với pc-dist trong dự án. Logo SVG, biểu tượng ICO và 5 tệp phông chữ trùng từng byte. Ảnh cửa sổ trùng toàn bộ điểm ảnh RGBA của biểu tượng gốc 256 × 256. Đã kiểm tra 1.341 mã emoji ứng với 1.318 tệp PNG. Có thể chạy lại bằng `python tools/check_assets.py` khi có thư mục app gốc và Pillow.

QR trong ảnh chỉ chứa văn bản thử. Mọi ảnh chat dùng dữ liệu mẫu. Giao diện dùng tài nguyên từ bộ Zalo PC trong dự án, chưa kiểm chứng trùng từng điểm ảnh. Chưa xác minh đồng bộ trọn lịch sử điện thoại, E2EE đầy đủ hoặc cuộc gọi hai chiều với ứng dụng chính thức. Chat cá nhân dựa vào dữ liệu gần nhất và lịch sử nhận trên máy. Gọi đến chỉ hỗ trợ một đối một. Chuyển tiếp gửi lại nội dung văn bản. Tệp gửi giới hạn 8 MiB.

## Chạy lại trên Windows

Từ thư mục zalo-go, chạy trong PowerShell. Các lệnh đo dùng dữ liệu mô phỏng và thư mục lịch sử tạm. Kết quả mặc định nằm trong dist.

```powershell
.\\build.ps1
.\\tools\\measure.ps1
.\\tools\\measure.ps1 -RepeatOnly -LogPath .\\dist\\load-windows-repeat.txt
```

Sau khi cập nhật đủ năm nhật ký trong docs, chạy `python tools/report.py` để kiểm tra số lượng và tạo lại báo cáo.
"""


def main() -> None:
    parser = argparse.ArgumentParser(description="Validate logs and regenerate KIEM-THU.md.")
    parser.add_argument("--docs", type=Path, default=DEFAULT_DOCS, help="directory containing measurement logs")
    parser.add_argument("--output", type=Path, default=None, help="output markdown path (default: <docs>/KIEM-THU.md)")
    parser.add_argument("--date", default="17/12/2026", help="report date label (DD/MM/YYYY)")
    parser.add_argument("--check", action="store_true", help="validate logs and report generation without writing files")
    args = parser.parse_args()
    docs = args.docs.resolve()
    report = build_report(docs, args.date)
    if not args.check:
        out = args.output.resolve() if args.output else (docs / "KIEM-THU.md")
        out.write_text(report, encoding="utf-8")
    print(report.split("## Cách đo")[0])


if __name__ == "__main__":
    main()
