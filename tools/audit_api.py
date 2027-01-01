"""Compare local Go HTTP calls with a user-supplied, formatted PC renderer.

Static evidence only. No session, network, cookie, upstream source copy or
account data is required. Absence of a direct call is not absence of a feature.
"""
from __future__ import annotations

import argparse
import csv
import json
import re
import subprocess
from collections import Counter, defaultdict
from pathlib import Path

ROUTE = re.compile(r'["`](/api/[\w./-]+)')
PC_ROUTE = re.compile(r"""["'\x60](?:https://[a-z0-9.-]+)?(/api/[\w./-]+)""", re.I)
RECEIVER = re.compile(r"^func \(\w+ \*(\w+)\) (\w+)\(")
NUMBER = r"(?:\d+(?:e\d+)?)"
TABLE = re.compile(r'\b(?:commandId|CMD):\s*(' + NUMBER + r'),\s*(?:path|PATH):\s*"(/api/[\w./-]+)"')
PAIR = re.compile(r'(?<![\w$])[\w$]+\(\s*(' + NUMBER + r'),\s*"(/api/[\w./-]+)"\s*\)')
CALL = re.compile(r"\._(get|post)(?:SendMsg|File|Multipart)?\s*\(", re.I)
APP = Path(__file__).resolve().parents[1]


def functions(root: Path):
    source = root / "client" if (root / "client/client.go").is_file() else root
    for f in sorted(source.glob("*.go")):
        if f.name.endswith("_test.go"):
            continue
        lines = f.read_text(encoding="utf-8").splitlines()
        method = ""
        for i, line in enumerate(lines):
            if line.startswith("func "):
                match = RECEIVER.match(line)
                method = (match[1].removesuffix("Service") + "." + match[2]) if match else ""
            if not line.lstrip().startswith("//"):
                yield f.relative_to(root).as_posix(), lines, i, method


def go_calls(core):
    for filename, lines, i, name in functions(core):
        line = lines[i]
        label = re.search(r'\.manage\(ctx, "(\w+)", (\d+)', line)
        if name.startswith("Label.") and label:
            yield "/api/convlabel/manage/" + label[1], "POST", label[2], filename, i + 1, name
            continue
        routes = ROUTE.findall(line)
        if not routes or line.find('"/api/convlabel/manage/"+path') >= 0:
            continue
        if len(routes) > 1:
            ids = re.findall(r"\b\d{4,5}\b", line[line.rfind('"') + 1:])
            for index, route in enumerate(routes):
                yield route, "POST", ids[index] if index < len(ids) else "", filename, i + 1, name
            continue
        route = routes[0]
        verb = ""
        if re.search(r"\b(?:SessionGet\w*|getCall|GetPlainSigned|MethodGet)\b", line):
            verb = "GET"
        elif re.search(r"\b(?:SessionPost\w*|post|PostPlainForm|MethodPost)\b", line):
            verb = "POST"
        elif Path(filename).name in ("service_file.go", "conversation_delete.go") and "path" in line:
            verb = "POST"
        cmd = re.search(r'"/api/[\w./-]+",\s*(\d+)\b', line)
        if not cmd and i + 1 < len(lines) and "path " in line:
            cmd = re.search(r"\bcmd :?= (\d+)", lines[i + 1])
        if not cmd:
            # Some transports pass command IDs only to the envelope validator.
            for nxt in lines[i + 1:i + 22]:
                if nxt.startswith("func ") or '"/api/' in nxt:
                    break
                cmd = re.search(r"checkEnvelope\(\w+,\s*(\d+)\)", nxt)
                if cmd:
                    break
        yield route, verb, cmd[1] if cmd else "", filename, i + 1, name


def desktop_calls(path, startup=None):
    lines = path.read_text(encoding="utf-8").splitlines()
    ids, methods, evidence = defaultdict(set), defaultdict(set), defaultdict(set)
    for i, line in enumerate(lines):
        if '/api/' not in line:
            continue
        for pattern in (TABLE, PAIR):
            for match in pattern.finditer(line):
                cmd, route = match.groups()
                ids[route].add(str(int(float(cmd))))
                evidence[route].add(i + 1)
        for route in PC_ROUTE.findall(line):
            evidence[route].add(i + 1)
            if TABLE.search(line) or PAIR.search(line):
                continue
            # Bind only the first transport call in the same method and
            # stop before a different literal, declaration or branch.
            tail = [line]
            if i and re.search(r"\._(?:get|post)\(\s*$", lines[i - 1]):
                tail.insert(0, lines[i - 1])
            for part in lines[i + 1:i + 26]:
                if re.match(r"^\s*static (?:async )?\w+\(", part) or part.strip() == "}":
                    break
                tail.append(part)
            fragment = " ".join(p.strip() for p in tail)
            call = CALL.search(fragment)
            if call:
                methods[route].add(call[1].upper())
                args = fragment[call.end():].split(");", 1)[0]
                command = re.search(r"(?:^|,\s*)(\d{5}|\d{1,2}e3)(?=\s*[,)]|\s*$)", args)
                if command and len(PC_ROUTE.findall(fragment)) == 1:
                    ids[route].add(str(int(float(command[1]))))
    linked = defaultdict(set)
    locations = defaultdict(set)

    def bind(route, verb, command, source):
        command = str(command)
        if route not in evidence:
            return
        ids[route].add(command)
        linked[route, command].add(verb)
        locations[route, command].add(source)

    # Some helpers construct the final path later. Check both the route
    # declaration AND the transport call, against the local JS version.
    def at(number, fragment):
        return len(lines) >= number and fragment in lines[number - 1]

    def span(start, stop):
        return " ".join(line.strip() for line in lines[start - 1:stop])

    # Dynamic command constants exported by separate webpack modules.
    # The position is accepted only when the declaration still contains
    # the expected name and value. No data is imported from the Go code.
    constants = [
        (352734, 352730, "convlabel/manage/add", "OCRf", "b", "a"),
        (352735, 352731, "convlabel/manage/update", "OCRf", "h", "g"),
        (352736, 352732, "convlabel/manage/delete", "OCRf", "d", "c"),
        (352737, 352733, "convlabel/manage/reorder", "OCRf", "f", "e"),
        (700629, 700627, "conv/blocksharing/getConvers", "n06Z", "b", "a"),
        (700630, 700628, "conv/blocksharing/updateConvers", "n06Z", "d", "c"),
        (449491, 449489, "v1/emoji-status/resource-config", "Vjnf", "d", "c"),
        (449492, 449490, "v1/emoji-status/friends", "Vjnf", "b", "a"),
        (688056, 688055, "aifeatures/voice2text", "lczR", "b", "a"),
        (364255, 364256, "banner/v1/info", "PLyl", "c", "a"),
    ]
    # 26.12.20 moved the modules. As with the older renderer, a line
    # number by itself never counts as evidence.
    constants += [
        (384503, 384499, "convlabel/manage/add", "OCRf", "b", "a"),
        (384504, 384500, "convlabel/manage/update", "OCRf", "h", "g"),
        (384505, 384501, "convlabel/manage/delete", "OCRf", "d", "c"),
        (384506, 384502, "convlabel/manage/reorder", "OCRf", "f", "e"),
        (768991, 768989, "conv/blocksharing/getConvers", "n06Z", "b", "a"),
        (768992, 768990, "conv/blocksharing/updateConvers", "n06Z", "d", "c"),
        (485768, 485766, "v1/emoji-status/resource-config", "Vjnf", "d", "c"),
        (485769, 485767, "v1/emoji-status/friends", "Vjnf", "b", "a"),
        (754371, 754370, "aifeatures/voice2text", "lczR", "b", "a"),
        (396546, 396547, "banner/v1/info", "PLyl", "c", "a"),
    ]
    lazy = startup.read_text(encoding="utf-8") if startup else ""
    # Two different helpers share 12390 and /api/znoise. Only getnuid
    # is called by the V1 restore path. Bind it to its own URL variable,
    # host and command. A route-only hit could also be getNoisedUids (GET).
    use = re.search(r"\.getnuid\(", lazy)
    if use:
        for n in sorted(evidence.get("/api/znoise", ())):
            if "https://zwid.api.zalo.me/api/znoise?" not in lines[n - 1]:
                continue
            method = span(max(1, n - 12), n).rsplit("static ", 1)[-1]
            method += " " + span(n + 1, n + 3).split("static ", 1)[0]
            part = re.search(r"""(?:let|var|const)\s+([\w$]+)\s*=\s*["']https://zwid\.api\.zalo\.me/api/znoise\?["']""", method)
            if (part and method.startswith("getnuid(")
                    and re.search(r"\._post\(\s*" + re.escape(part[1]) +
                                  r'\s*,\s*"params="\s*\+\s*[\w$]+\s*,\s*null\s*,\s*12390\s*\)',
                                  method[part.end():].split("}", 1)[0])):
                bind("/api/znoise", "POST", "12390", f"renderer:{n} startup@{use.start()}")
    for line, number, suffix, module, name, code in constants:
        route = "/api/" + suffix
        if not at(line, '"' + route + '"'):
            continue
        definition = re.search(r"=\s*(\d{5})\b", lines[number - 1])
        if not definition:
            continue
        cmd = definition[1]
        ids[route].add(cmd)
        evidence[route].add(number)
        if module == "PLyl" and at(613696, '"PLyl"') and at(613794, "o.c") and at(613796, "_get(r, n, o.a)"):
            bind(route, "GET", cmd, "renderer:613794-613796")
            continue
        if module == "PLyl" and at(666319, '"PLyl"') and at(666417, "o.c") and at(666419, "_get(i, n, o.a)"):
            bind(route, "GET", cmd, "renderer:666417-666419")
            continue
        for imported in re.finditer(r'(\w+)=\w+\("' + module + r'"\)', lazy):
            alias = re.escape(imported[1])
            block = lazy[imported.start():imported.start() + 2400]
            if module == "OCRf":
                if ("path:" + alias + "." + name + ",commandId:" + alias + "." + code in block
                        and "._post(i,r,null,t)" in block and "getLabelDomain" in block):
                    bind(route, "POST", cmd, "startup@" + str(imported.start()))
            else:
                found = re.search(r"\b" + alias + r"\." + name +
                                  r"\b.{0,350}?\._(get|post)\([^()]{0,70}," +
                                  alias + r"\." + code + r"\)", block)
                if found:
                    bind(route, found[1].upper(), cmd, "startup@" + str(imported.start() + found.start()))

    for line, stop, suffix, verb, cmd in [
        (598354, 598378, "login/loginByPasswv2", "POST", "11176"),
        (600970, 600979, "social/profile/updatelang", "GET", "11289"),
        (601114, 601115, "setting/rating", "GET", "12110"),
        (650278, 650302, "login/loginByPasswv2", "POST", "11176"),
        (652895, 652904, "social/profile/updatelang", "GET", "11289"),
        (653039, 653040, "setting/rating", "GET", "12110"),
    ]:
        route = "/api/" + suffix
        if at(line, route) and at(stop, "._" + verb.lower() + "(") and at(stop, cmd):
            bind(route, verb, cmd, f"renderer:{line}-{stop}")

    for group, direct, path_line, transport in [
        (599088, 599089, 599093, 599100),
        (651013, 651014, 651018, 651025),
    ]:
        if at(path_line, "/gif?") and at(transport, "this._post(E,"):
            for line, service in [(group, "group"), (direct, "message")]:
                num = re.search(r"v = (\d+)", span(line, line))
                if num:
                    bind(f"/api/{service}/gif", "POST", num[1], f"renderer:{line}-{transport}")

    # Bind factories only when both the route and its transport are present.
    for factory, sender, retry, first, last in [
        (172296, 172541, 173859, 193423, 193493),
        (181734, 181979, 183297, 215245, 215306),
    ]:
        if (at(factory, "getInfoUploadFromData") and at(sender, "_post(e, t, n, n.zcommandId)")
                and at(retry, "_post(e, t, n, n.zcommandId)")):
            for route, points in evidence.items():
                for line in points:
                    if first <= line <= last and len(ids[route]) == 1:
                        bind(route, "POST", next(iter(ids[route])), f"renderer:{line},{sender},{retry}")
    for group, direct, sender, first, last in [
        (599715, 599719, 599722, 491950, 493387),
        (651640, 651644, 651647, 536538, 537977),
    ]:
        if not (at(group, "/api/e2ee/pc/group/") and at(direct, "/api/e2ee/pc/message/") and at(sender, "_postSendMsg(")):
            continue
        for line in range(first, last + 1):
            if not at(line, ".sendMsgE2ee("):
                continue
            call = span(line, line + 10).split(");", 1)[0]
            for code in re.findall(r"\b(?:16[01]\d\d|16e3)\b", call):
                cmd = str(int(float(code)))
                for route, known_ids in ids.items():
                    if route.startswith("/api/e2ee/pc/") and cmd in known_ids and '"' + route.split("/")[-1] + '"' in call:
                        bind(route, "POST", cmd, f"renderer:{line},{sender}")

    for match in re.finditer(r'\.(get|post)\(\w+\.ApiCommand\.(\w+)\b', lazy):
        for line in (*range(486330, 486335), *range(530913, 530918)):
            if not at(line, match[2] + ":"):
                continue
            table = TABLE.search(lines[line - 1])
            if table:
                bind(table[2], match[1].upper(), table[1], "startup@" + str(match.start()))
    for match in re.finditer(r'(/api/(?:social/(?:reuse-avatar|avatar-list|del-avatars)|friendboard/\w+|message/sticker/ai/list))\?', lazy):
        fragment = lazy[match.end():match.end() + 250]
        transport = re.search(r'\.(getRequest|_get|makeGETRequest_)\(\w+,null,(\d{5})\)', fragment)
        if transport:
            name = transport[1]
            if name != "_get" and not re.search(name + r'\([^)]*\)\{return \w+\.default\._get\(', lazy):
                continue
            bind(match[1], "GET", transport[2], "startup@" + str(match.start()))
    # The subtab path is interpolated into a URL. Match the same request
    # variable and method without crossing a different route or transport.
    for match in re.finditer(r'\basync\s+sendConversationBoxSeen\(\w+\)\s*\{\s*try\s*\{', lazy):
        body = lazy[match.end():match.end()+750].split(";", 1)[0].split("}catch", 1)[0]
        urls = list(ROUTE.finditer(body))
        if len(urls) != 1 or urls[0][1] != "/api/subtab/seen":
            continue
        url = re.search(r'(\w+)\s*=\s*`\$\{\w+\}\$\{\s*$', body[:urls[0].start()])
        send = CALL.search(body)
        if not url or not send or send.start() < urls[0].end():
            continue
        args = re.match(r'\s*(\w+),\s*\w+,\s*\{[^{}]*\},\s*(\d{5})\s*[,)]', body[send.end():])
        if args and args[1] == url[1]:
            bind(urls[0][1], send[1].upper(), args[2], "startup@" + str(match.start()))
    return ids, methods, evidence, linked, locations


def join(values):
    return ",".join(map(str, sorted(values)))


def screen(route, method):
    service = method.split(".")[0]
    if route.startswith("/api/syncmsg") or route.startswith("/api/preloadconvers/") or service == "Cloud":
        return "Lịch sử và đồng bộ"
    if "sticker" in route.lower() or "gif" in route or "giphy" in route:
        return "Sticker và GIF"
    if "deleteconver" in route.lower() or route.endswith("/deleteConv"):
        return "Danh sách chat"
    if service == "Group" and any(t in route for t in ("/sms", "/quote", "/link", "/mention", "/seen", "/typing", "/react", "/undo", "/delivered", "/deletemsg", "/forward", "/contact")):
        return "Tin nhắn"
    return {
        "Group": "Nhóm và cộng đồng", "Profile": "Hồ sơ và quyền riêng tư", "File": "Tệp và đa phương tiện",
        "Board": "Bảng tin và công việc", "E2EE": "Tin nhắn mã hóa", "Friend": "Danh bạ và kết bạn",
        "Call": "Cuộc gọi", "Message": "Tin nhắn", "Sticker": "Sticker và GIF", "Auth": "Đăng nhập và phiên",
        "Conv": "Danh sách chat", "Catalog": "Danh mục sản phẩm", "Setting": "Cài đặt", "Translate": "Dịch và giọng nói",
        "Label": "Phân loại hội thoại", "Poll": "Bình chọn", "Transfer": "Chuyển dữ liệu", "Alias": "Danh bạ và kết bạn",
        "AutoReply": "Trả lời tự động", "QuickMsg": "Tin nhắn nhanh",
    }.get(service, service)


def compare(method, cmd, pc_verbs, pc_ids, found):
    if not found:
        return "no_literal"
    checks = []
    for label, value, observed in (("verb", method, pc_verbs), ("cmd", cmd, pc_ids)):
        if not value or not observed:
            checks.append("unknown_" + label)
        elif value not in observed:
            checks.append("different_" + label)
        elif len(observed) > 1:
            checks.append("multiple_" + label)
    return ",".join(checks) or "match"


def write_other_routes(path, routes, ids, methods, evidence, linked):
    # Differences in literal paths include legacy versions and URL prefixes.
    # A missing string alone cannot establish a missing feature.
    by_route = defaultdict(set)
    for (route, _), verbs in linked.items():
        by_route[route].update(verbs)
    with path.open("w", newline="", encoding="utf-8") as out:
        writer = csv.writer(out, delimiter="\t", lineterminator="\n")
        writer.writerow(["route", "pc_http", "pc_cmd", "pc_lines"])
        for route in sorted(set(evidence) - routes):
            if route != "/api/":
                writer.writerow([route, join(methods[route] | by_route[route]), join(ids[route]), join(evidence[route])])


def write_bundle_routes(path, root, routes):
    """Count files with the exact path, including lazy and worker chunks."""
    if not root.is_dir():
        raise ValueError("expected a directory of PC JS bundles")
    counts = Counter()
    files = sorted(root.rglob("*.js"))
    if not files:
        raise ValueError("no JavaScript files found in bundle directory")
    literal = re.compile(r"/api/[\w./-]+")
    for js in files:
        hits = set(literal.findall(js.read_text(encoding="utf-8")))
        counts.update(hits.intersection(routes))
    with path.open("w", newline="", encoding="utf-8") as out:
        writer = csv.writer(out, delimiter="\t", lineterminator="\n")
        writer.writerow(["status", "route", "js_match_count"])
        for route in sorted(routes):
            writer.writerow(["PRESENT" if counts[route] else "MISSING", route, counts[route]])
    return len(files), len(counts)


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--core", type=Path, required=True)
    ap.add_argument("--renderer", type=Path, required=True)
    ap.add_argument("--startup", type=Path, help="Optional main-startup JS bundle from the same release")
    ap.add_argument("--out", type=Path, default=APP / "docs/API-CONTRACTS.tsv")
    ap.add_argument("--go-index", type=Path, help="Cached JSON from go run ./tools/apirefs")
    ap.add_argument("--other-routes", type=Path, help="Also list renderer literals with no exact Go route")
    ap.add_argument("--bundle", type=Path, help="Directory of all JS chunks, including workers")
    ap.add_argument("--route-check", type=Path, default=APP / "docs/API-ROUTE-CROSSCHECK.tsv")
    args = ap.parse_args()
    ids, methods, evidence, linked, locations = desktop_calls(args.renderer, args.startup)
    index = (args.go_index.read_bytes() if args.go_index else
             subprocess.check_output(["go", "run", "./tools/apirefs"], cwd=APP))
    sites = json.loads(index)
    rows, routes = [], set()
    for route, method, cmd, file, line, name in go_calls(args.core):
        routes.add(route)
        if name == "Client.deleteConversationAt":
            name = ("Group" if "/group/" in route else "Message") + ".DeleteConversationAt"
        # Prefer the exact route + command pair for endpoints with multiple
        # valid operations. Never use a method bound to some other command.
        known = linked.get((route, cmd))
        pc_verbs = known or methods[route]
        pc_ids = {cmd} if known else ids[route]
        status = compare(method, cmd, pc_verbs, pc_ids, evidence.get(route))
        refs = sites.get(name, {})
        rows.append([status, route, method, join(pc_verbs), cmd, join(pc_ids),
                     file + ":" + str(line), name, join(refs.get("Direct") or []),
                     join(refs.get("Via") or []), join(refs.get("Possible") or []),
                     join(evidence.get(route, [])), join(locations[route, cmd]), screen(route, name)])
    if args.bundle:
        files, present = write_bundle_routes(args.route_check, args.bundle, routes)
        print(f"{present}/{len(routes)} Go paths found across {files} JS files")
    if args.other_routes:
        write_other_routes(args.other_routes, routes, ids, methods, evidence, linked)
    with args.out.open("w", newline="", encoding="utf-8") as out:
        writer = csv.writer(out, delimiter="\t", lineterminator="\n")
        writer.writerow(["classification", "route", "go_http", "pc_http", "go_cmd",
                         "pc_cmd", "core", "method", "direct_app_references", "via_core", "possible_interface", "pc_lines", "indirect_transport", "screen"])
        writer.writerows(sorted(rows, key=lambda row: row[1:]))
    print(f"{len(routes)} routes, {len(rows)} calls")
    print(Counter(row[0] for row in rows))
    print(Counter("direct" if r[8] else "core_wrapper" if r[9] else
                  "interface_candidate" if r[10] else "unresolved" for r in rows))
    for row in rows:
        if "different" in row[0]:
            print(*row[:7])


if __name__ == "__main__":
    main()
