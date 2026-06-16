#!/usr/bin/env python3
"""Audit production-grade backend-photobooth - evaluasi NYATA per poin via LLM."""

import json
import os
import re
import subprocess
import sys
import time
import hashlib
import sqlite3
import urllib.request
import urllib.parse
from collections import OrderedDict

HERMES_DIR = "/home/ubuntu/projects/photobooth/hermes"
REPO_DIR = "/home/ubuntu/projects/photobooth/backend-photobooth"
CHECKLIST_FILE = os.path.join(REPO_DIR, "AUDIT_CHECKLIST.md")
PROGRESS_FILE = os.path.join(HERMES_DIR, "real_audit_progress.json")
REPORT_FILE = os.path.join(HERMES_DIR, "real_audit_report.md")
TASKS_DB = os.path.join(HERMES_DIR, "state", "backend", "tasks.db")
ROUTER_URL = "http://localhost:20128/v1/chat/completions"

EXCLUDE_DIRS = {".git", "vendor", "uploads", "tests/testdata", ".hermes-wt"}
TELEGRAM_BOT_TOKEN = os.environ.get("TELEGRAM_BOT_TOKEN", "")
TELEGRAM_CHAT_ID = os.environ.get("TELEGRAM_CHAT_ID", "")


def load_model_name():
    try:
        with open(os.path.join(HERMES_DIR, "config.backend.json")) as f:
            cfg = json.load(f)
        return cfg["models"].get("scanner", "qd/qmodel_latest")
    except Exception:
        return "qd/qmodel_latest"


MODEL = load_model_name()


def send_telegram(text):
    if not TELEGRAM_BOT_TOKEN or not TELEGRAM_CHAT_ID:
        print("  [telegram] token/chat_id kosong, skip kirim")
        return
    if len(text) > 3900:
        text = text[:3900] + "\n...(dipotong)"
    data = urllib.parse.urlencode({"chat_id": TELEGRAM_CHAT_ID, "text": text}).encode()
    req = urllib.request.Request(
        f"https://api.telegram.org/bot{TELEGRAM_BOT_TOKEN}/sendMessage", data=data
    )
    try:
        urllib.request.urlopen(req, timeout=10)
    except Exception as e:
        print(f"  [telegram] gagal kirim: {e}")


def parse_checklist(path):
    points = []
    category = None
    with open(path, "r", encoding="utf-8") as f:
        for line in f:
            line = line.rstrip("\n")
            cat_match = re.match(r"^##\s+(.+?)\s*\(\d+\s*poin\)", line)
            if cat_match:
                category = cat_match.group(1).strip()
                continue
            point_match = re.match(r"^(\d+)\.\s+(.+)$", line)
            if point_match:
                points.append({
                    "num": int(point_match.group(1)),
                    "category": category or "Tanpa Kategori",
                    "text": point_match.group(2).strip(),
                })
    return points


def load_progress():
    if os.path.exists(PROGRESS_FILE):
        try:
            with open(PROGRESS_FILE, "r") as f:
                data = json.load(f)
            if isinstance(data.get("completed"), dict):
                return data
        except Exception:
            pass
    return {"completed": {}, "started_at": time.strftime("%Y-%m-%d %H:%M:%S")}


def save_progress(progress):
    with open(PROGRESS_FILE, "w") as f:
        json.dump(progress, f, indent=2, ensure_ascii=False)


def extract_keywords(text):
    stopwords = {
        "yang", "atau", "dengan", "untuk", "dari", "tidak", "ada", "jika",
        "sudah", "akan", "ini", "itu", "punya", "pernah", "dilakukan",
        "konsisten", "jelas", "diganti", "ditegakkan", "saat", "bukan",
    }
    words = re.findall(r"[A-Za-z][A-Za-z0-9_\-]{2,}", text)
    keywords = [w for w in words if w.lower() not in stopwords]
    return keywords[:6]


def find_relevant_files(keywords, max_files=4, max_bytes=8000):
    if not keywords:
        return {}
    pattern = "|".join(re.escape(k) for k in keywords)
    try:
        result = subprocess.run(
            ["grep", "-rliE", pattern, REPO_DIR,
             "--include=*.go", "--include=*.yml", "--include=*.yaml",
             "--include=Dockerfile*", "--include=*.sql", "--include=Makefile"],
            capture_output=True, text=True, timeout=15,
        )
        files = [f for f in result.stdout.splitlines()
                 if not any(ex in f for ex in EXCLUDE_DIRS)]
    except Exception:
        files = []

    contents = {}
    for fp in files[:max_files]:
        try:
            with open(fp, "r", errors="ignore") as f:
                data = f.read(max_bytes)
            contents[os.path.relpath(fp, REPO_DIR)] = data
        except Exception:
            continue
    return contents


def parse_llm_json(text):
    text = text.strip()
    if text.startswith("```"):
        text = re.sub(r"^```(?:json)?\s*\n?", "", text)
        text = re.sub(r"\n?```\s*$", "", text)
    text = text.strip()
    try:
        return json.loads(text)
    except Exception:
        pass
    start, end = text.find("{"), text.rfind("}")
    if start != -1 and end != -1 and end > start:
        try:
            return json.loads(text[start:end + 1])
        except Exception:
            pass
    return None


def call_llm(point, file_contents):
    if file_contents:
        context_text = "\n\n".join(
            f"--- {path} ---\n{content}" for path, content in file_contents.items()
        )
    else:
        context_text = (
            "(Tidak ada file relevan ditemukan otomatis di kode. Jika poin ini "
            "bersifat kebijakan/operasional yang tidak tercermin di kode, "
            "tandai status FAIL dengan rekomendasi yang jelas, bukan ERROR.)"
        )

    prompt = f"""Kamu adalah code auditor senior untuk backend Go (Gin + GORM + PostgreSQL).

Poin audit:
"{point['text']}"
(Kategori: {point['category']})

Kode relevan dari repo:
{context_text}

Tentukan status: PASS, PARTIAL, atau FAIL. Sebutkan file/baris yang menjadi dasar evaluasi dan beri rekomendasi singkat jika bukan PASS.

Jawab HANYA JSON murni, tanpa markdown, tanpa teks lain:
{{"status": "PASS|PARTIAL|FAIL", "file": "path atau null", "reasoning": "...", "recommendation": "..."}}
"""

    payload = json.dumps({
        "model": MODEL,
        "max_tokens": 800,
        "messages": [{"role": "user", "content": prompt}],
    }).encode()

    req = urllib.request.Request(
        ROUTER_URL, data=payload, headers={"Content-Type": "application/json"}
    )
    try:
        with urllib.request.urlopen(req, timeout=150) as resp:
            data = json.loads(resp.read().decode())
    except Exception as e:
        return {"status": "ERROR", "file": None, "reasoning": str(e), "recommendation": ""}

    try:
        text = data["choices"][0]["message"]["content"]
    except Exception:
        try:
            text = data["content"][0]["text"]
        except Exception:
            text = json.dumps(data)

    parsed = parse_llm_json(text)
    if not isinstance(parsed, dict) or parsed.get("status") not in ("PASS", "PARTIAL", "FAIL"):
        return {"status": "ERROR", "file": None,
                "reasoning": f"Response tidak sesuai format: {text[:300]}", "recommendation": ""}
    return parsed


def queue_fix_task(point, result):
    status = result.get("status")
    if status not in ("FAIL", "PARTIAL"):
        return False
    fingerprint = hashlib.sha256(
        f"audit-point-{point['num']}-{point['text']}".encode()
    ).hexdigest()[:16]
    severity = "high" if status == "FAIL" else "medium"
    cat_lower = (point.get("category") or "").lower()
    task_type = "security" if any(
        k in cat_lower for k in ("keamanan", "payment", "secrets")
    ) else "bug"

    title = f"[Audit #{point['num']}] {point['text']}"
    detail = (
        f"Status: {status}\nFile: {result.get('file')}\n"
        f"Alasan: {result.get('reasoning')}\nRekomendasi: {result.get('recommendation')}"
    )
    try:
        conn = sqlite3.connect(TASKS_DB)
        cur = conn.cursor()
        now = time.time()
        cur.execute(
            """INSERT OR IGNORE INTO tasks
               (fingerprint, type, severity, file, title, detail, status,
                attempts, last_error, source, created_at, updated_at)
               VALUES (?, ?, ?, ?, ?, ?, 'open', 0, NULL, 'audit_checklist', ?, ?)""",
            (fingerprint, task_type, severity, result.get("file"), title, detail, now, now),
        )
        conn.commit()
        inserted = cur.rowcount > 0
        conn.close()
        return inserted
    except Exception as e:
        print(f"  [queue_fix_task] gagal insert: {e}")
        return False


def append_report(point, result):
    with open(REPORT_FILE, "a", encoding="utf-8") as f:
        f.write(f"\n## Poin {point['num']}: {point['text']}\n")
        f.write(f"- Kategori: {point['category']}\n")
        f.write(f"- Status: {result.get('status')}\n")
        f.write(f"- File: {result.get('file')}\n")
        f.write(f"- Alasan: {result.get('reasoning')}\n")
        f.write(f"- Rekomendasi: {result.get('recommendation')}\n")


def format_category_msg(category, cat_results):
    pass_n = sum(1 for _, r in cat_results if r.get("status") == "PASS")
    fail_n = sum(1 for _, r in cat_results if r.get("status") == "FAIL")
    partial_n = sum(1 for _, r in cat_results if r.get("status") == "PARTIAL")
    error_n = sum(1 for _, r in cat_results if r.get("status") == "ERROR")
    emoji_map = {"PASS": "✅", "PARTIAL": "⚠️", "FAIL": "❌", "ERROR": "🛑"}
    lines = [f"📂 {category}", "------------------------"]
    for point, result in cat_results:
        e = emoji_map.get(result.get("status"), "❓")
        lines.append(f"{e} {point['num']}. {point['text'][:80]}")
    lines.append("------------------------")
    lines.append(f"Pass {pass_n} | Partial {partial_n} | Fail {fail_n} | Error {error_n}")
    return "\n".join(lines)


def main():
    if "--reset" in sys.argv:
        for f in (PROGRESS_FILE, REPORT_FILE):
            if os.path.exists(f):
                os.remove(f)
        print("Progress & report di-reset.")
        return

    no_queue = "--no-queue" in sys.argv

    points = parse_checklist(CHECKLIST_FILE)
    if not points:
        print(f"Tidak ada poin terbaca dari {CHECKLIST_FILE}.")
        return

    progress = load_progress()
    completed = progress["completed"]

    send_telegram(f"🚀 Real audit dimulai\nTotal poin: {len(points)}\nSudah selesai sebelumnya: {len(completed)}")

    by_category = OrderedDict()
    for point in points:
        by_category.setdefault(point["category"], []).append(point)

    queued_count = 0

    for category, cat_points in by_category.items():
        pending = [p for p in cat_points if str(p["num"]) not in completed]
        if not pending:
            continue

        print(f"\n##### {category} ({len(pending)} poin) #####")
        cat_results = []

        for point in pending:
            print(f"--- Poin {point['num']}: {point['text']} ---")
            keywords = extract_keywords(point["text"])
            file_contents = find_relevant_files(keywords)
            print(f"  keywords={keywords} file={list(file_contents.keys())}")

            result = call_llm(point, file_contents)
            status = result.get("status")
            print(f"  -> {status}")

            if status == "ERROR":
                cat_results.append((point, result))
                time.sleep(5)
                continue

            completed[str(point["num"])] = {
                "category": point["category"],
                "text": point["text"],
                "status": status,
                "file": result.get("file"),
                "reasoning": result.get("reasoning"),
                "recommendation": result.get("recommendation"),
                "checked_at": time.strftime("%Y-%m-%d %H:%M:%S"),
            }
            save_progress(progress)
            append_report(point, result)

            if not no_queue and status in ("FAIL", "PARTIAL"):
                if queue_fix_task(point, result):
                    queued_count += 1

            cat_results.append((point, result))
            time.sleep(5)

        send_telegram(format_category_msg(category, cat_results))

    send_telegram(
        f"🏁 Real audit selesai siklus ini.\n"
        f"Total dievaluasi: {len(completed)}/{len(points)}\n"
        f"Task perbaikan baru di-queue: {queued_count}\n"
        f"Detail: real_audit_report.md"
    )
    print(f"\nSelesai. {len(completed)}/{len(points)} poin, {queued_count} task baru di-queue.")


if __name__ == "__main__":
    main()
