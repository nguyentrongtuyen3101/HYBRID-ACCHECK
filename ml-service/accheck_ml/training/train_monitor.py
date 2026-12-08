"""
Trang theo dõi tiến độ train DeBERTa trên trình duyệt (chỉ dùng thư viện chuẩn).

Đọc file tiến độ do train_deberta_extractor.py --progress-file ghi ra, kèm CPU/RAM của container train và đuôi log.

Chạy (từ ml-service):
  python -m accheck_ml.training.train_monitor --progress data/models/curve-xsmall/progress.jsonl \\
      --log /đường/dẫn/train.log --container accheck-curve
Rồi mở http://localhost:8765
"""
from __future__ import annotations

import argparse
import json
import subprocess
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

PAGE = r"""<!doctype html>
<html lang="vi"><head><meta charset="utf-8"><title>Theo dõi train DeBERTa</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>
:root{--bg:#f6f7f9;--card:#fff;--ink:#1d2430;--muted:#6b7380;--line:#e3e6eb;--acc:#2f6fde;--ok:#1f9d63;--warn:#c98a12;--err:#d14343}
@media (prefers-color-scheme: dark){:root{--bg:#15181d;--card:#1d2128;--ink:#e6e9ee;--muted:#9aa3af;--line:#2c323b;--acc:#6b9cf5;--ok:#3cc285;--warn:#e0a93b;--err:#ef6b6b}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--ink);font:14px/1.5 system-ui,-apple-system,Segoe UI,Roboto,sans-serif}
main{max-width:1100px;margin:0 auto;padding:24px}
h1{font-size:20px;margin:0}h2{font-size:15px;margin:0 0 12px}
.top{display:flex;align-items:center;gap:12px;flex-wrap:wrap;margin-bottom:18px}
.pill{padding:3px 10px;border-radius:999px;font-size:12px;font-weight:600;color:#fff}
.muted{color:var(--muted)}.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(320px,1fr));gap:16px}
.card{background:var(--card);border:1px solid var(--line);border-radius:10px;padding:16px;margin-bottom:16px}
.bar{height:12px;background:var(--line);border-radius:6px;overflow:hidden;margin:10px 0}
.bar>div{height:100%;background:var(--acc);transition:width .5s}
.kv{display:grid;grid-template-columns:auto 1fr;gap:4px 14px}.kv b{font-weight:600}
table{width:100%;border-collapse:collapse;font-variant-numeric:tabular-nums}
th,td{padding:6px 8px;border-bottom:1px solid var(--line);text-align:right}th:first-child,td:first-child{text-align:left}
th{font-weight:600;color:var(--muted);font-size:12px}
pre{background:var(--bg);border:1px solid var(--line);border-radius:8px;padding:10px;max-height:260px;overflow:auto;font-size:12px;margin:0;white-space:pre-wrap}
svg text{fill:var(--muted);font-size:11px}
.legend{display:flex;gap:14px;font-size:12px;color:var(--muted)}.dot{display:inline-block;width:10px;height:10px;border-radius:50%;margin-right:4px;vertical-align:-1px}
</style></head><body><main>
<div class="top"><h1>Theo dõi train DeBERTa</h1><span id="status" class="pill" style="background:#888">…</span>
<span id="res" class="muted"></span><span class="muted" style="margin-left:auto">tự cập nhật mỗi 3 giây</span></div>
<div class="grid">
 <div class="card"><h2>Lần chạy hiện tại</h2><div id="cur" class="kv"></div><div class="bar"><div id="pbar" style="width:0"></div></div><div id="ptext" class="muted"></div></div>
 <div class="card"><h2>Loss và F1 trên tập val</h2><svg id="chart" viewBox="0 0 460 200" width="100%"></svg>
  <div class="legend"><span><span class="dot" style="background:var(--acc)"></span>loss train</span><span><span class="dot" style="background:var(--ok)"></span>F1 val (mỗi epoch)</span></div></div>
</div>
<div class="card"><h2>Đường học: thêm dữ liệu còn giúp không?</h2><table id="runs"></table>
 <p class="muted" style="margin:10px 0 0">F1 càng cao càng tốt (0–1). Nếu 50% → 100% gần như không tăng thì dữ liệu đã đủ.
 "Nhãn gốc tác giả" là phần test có nhãn do tác giả bộ dữ liệu gán (đáng tin hơn nhãn luật).</p></div>
<div class="card"><h2>F1 theo từng loại thực thể (tập test, lần chạy xong gần nhất)</h2><table id="ents"></table></div>
<div class="card"><h2>Log</h2><pre id="log"></pre></div>
</main><script>
const fmt=(x,d=3)=>x==null||isNaN(x)?'–':Number(x).toFixed(d);
const dur=s=>{if(s==null||!isFinite(s))return'–';s=Math.round(s);const h=Math.floor(s/3600),m=Math.floor(s%3600/60),r=s%60;return(h?h+' giờ ':'')+(m?m+' phút ':'')+(h?'':r+' giây')};
function runsFrom(ev){const runs=[];let cur=null;for(const e of ev){if(e.event==='start'){cur={...e,steps:[],logs:[],evals:[],t0:e.time};runs.push(cur)}else if(cur){
 if(e.event==='step')cur.steps.push(e);else if(e.event==='log'){if('eval_f1'in e)cur.evals.push(e);else if('loss'in e)cur.logs.push(e)}
 else if(e.event==='testing')cur.testing=e.time;else if(e.event==='done'){cur.done=e.time;cur.report=e.report}else if(e.event==='train_end')cur.trainEnd=e.time}}return runs}
function chart(run){const W=460,H=200,P=32,svg=document.getElementById('chart');if(!run||!run.logs.length){svg.innerHTML='<text x="20" y="100">chưa có số liệu</text>';return}
 const ms=run.max_steps||1,maxL=Math.max(...run.logs.map(l=>l.loss))*1.05||1,x=s=>P+(W-2*P)*s/ms,y=v=>H-P-(H-2*P)*v/maxL,y2=v=>H-P-(H-2*P)*v;
 let g=`<line x1="${P}" y1="${H-P}" x2="${W-P}" y2="${H-P}" stroke="var(--line)"/><line x1="${P}" y1="${P}" x2="${P}" y2="${H-P}" stroke="var(--line)"/>`;
 g+=`<text x="${P}" y="${H-10}">0</text><text x="${W-P-40}" y="${H-10}">${ms} bước</text><text x="2" y="${P+4}">${fmt(maxL,2)}</text><text x="${W-P+4}" y="${P+4}">1.0</text>`;
 g+=`<polyline fill="none" stroke="var(--acc)" stroke-width="1.6" points="${run.logs.map(l=>x(l.step)+','+y(l.loss)).join(' ')}"/>`;
 for(const e of run.evals)g+=`<circle cx="${x(e.step)}" cy="${y2(e.eval_f1)}" r="4" fill="var(--ok)"/><text x="${x(e.step)-14}" y="${y2(e.eval_f1)-8}">${fmt(e.eval_f1)}</text>`;
 svg.innerHTML=g}
function render(d){const runs=runsFrom(d.events),run=runs[runs.length-1],st=document.getElementById('status');
 let s='Chưa chạy',c='#888';if(run){if(run.done){s='Xong lần chạy cuối';c='var(--ok)'}else if(run.testing){s='Đang chấm tập test';c='var(--warn)'}else{s='Đang train';c='var(--acc)'}}
 if(!d.container_running&&run&&!run.done){s='Container đã dừng';c='var(--err)'}st.textContent=s;st.style.background=c;
 document.getElementById('res').textContent=d.stats?`CPU ${d.stats.cpu} · RAM ${d.stats.mem}`:'';
 if(run){const last=run.steps[run.steps.length-1]||{step:0},now=d.now,el=(run.trainEnd||now)-run.t0,sp=last.step?el/last.step:null,left=sp&&!run.trainEnd?(run.max_steps-last.step)*sp:0;
  document.getElementById('cur').innerHTML=`<span>Mô hình</span><b>${run.model}</b><span>Dữ liệu</span><b>${Math.round(run.fraction*100)}% tập train = ${run.train_size} câu (val ${run.val_size})</b>
  <span>Epoch</span><b>${fmt(last.epoch,2)} / ${run.epochs}</b><span>Đã chạy</span><b>${dur(el)}</b><span>Tốc độ</span><b>${sp?fmt(sp,2)+' giây/bước':'–'}</b>
  <span>Còn lại (ước)</span><b>${run.trainEnd?'đã train xong':dur(left)}</b>`;
  const pct=100*last.step/(run.max_steps||1);document.getElementById('pbar').style.width=pct+'%';
  document.getElementById('ptext').textContent=`bước ${last.step} / ${run.max_steps} (${fmt(pct,1)}%) · lần chạy ${runs.length}/${d.planned||'?'}`}
 chart(run);
 const G=['test (tất cả)','test — nhãn gốc tác giả','test — requirement','test — story','test_core (200 gốc)'];
 let t='<tr><th>Lần chạy</th><th>Số câu train</th><th>F1 val</th>'+G.map(g=>`<th>F1 ${g}</th>`).join('')+'<th>Thời gian</th></tr>';
 for(const r of runs){const rep=r.report&&r.report.test||{},ev=r.evals[r.evals.length-1];
  t+=`<tr><td>${Math.round(r.fraction*100)}%</td><td>${r.train_size}</td><td>${ev?fmt(ev.eval_f1):'–'}</td>`+G.map(g=>`<td>${rep[g]?fmt(rep[g]['micro avg'].f1):'–'}</td>`).join('')+`<td>${r.done?dur(r.done-r.t0):'…'}</td></tr>`}
 document.getElementById('runs').innerHTML=t;
 const fin=[...runs].reverse().find(r=>r.report&&r.report.test),E=['ROLE','ACTION','RESOURCE','SCOPE','CONDITION','EFFECT'];
 if(fin){let h='<tr><th>Nhóm câu</th>'+E.map(e=>`<th>${e}</th>`).join('')+'</tr>';for(const g of G){const rep=fin.report.test[g];if(!rep)continue;
  h+=`<tr><td>${g}</td>`+E.map(e=>rep[e]?`<td title="${rep[e].support} cụm">${fmt(rep[e].f1)}</td>`:'<td>–</td>').join('')+'</tr>'}
  document.getElementById('ents').innerHTML=h+`<tr><td colspan="7" class="muted" style="text-align:left">lần chạy ${Math.round(fin.fraction*100)}% dữ liệu · rê chuột lên ô để xem số cụm</td></tr>`}
 else document.getElementById('ents').innerHTML='<tr><td class="muted">chưa có lần chạy nào xong</td></tr>';
 const lg=document.getElementById('log'),bottom=lg.scrollTop+lg.clientHeight>=lg.scrollHeight-5;lg.textContent=d.log||'(chưa có log)';if(bottom)lg.scrollTop=lg.scrollHeight}
async function tick(){try{render(await (await fetch('/data')).json())}catch(e){document.getElementById('status').textContent='Mất kết nối tới monitor'}}
tick();setInterval(tick,3000);
</script></body></html>"""


def make_handler(args):
    class H(BaseHTTPRequestHandler):
        def log_message(self, *a):  # im lặng
            pass

        def send(self, code, body: bytes, ctype: str):
            self.send_response(code)
            self.send_header("Content-Type", ctype)
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            self.wfile.write(body)

        def do_GET(self):
            if self.path == "/":
                return self.send(200, PAGE.encode(), "text/html; charset=utf-8")
            if self.path != "/data":
                return self.send(404, b"not found", "text/plain")
            import time
            events = []
            p = Path(args.progress)
            if p.exists():
                for line in p.read_text(encoding="utf-8").splitlines():
                    try:
                        events.append(json.loads(line))
                    except json.JSONDecodeError:
                        pass
            raw = ""
            if args.log and Path(args.log).exists():
                raw = Path(args.log).read_bytes()[-20000:].decode("utf-8", "replace")
            elif args.container:  # không có file log → đọc docker logs của container train
                r = subprocess.run(["docker", "logs", "--tail", "300", args.container], capture_output=True,
                                   timeout=10)
                raw = (r.stdout + r.stderr).decode("utf-8", "replace")
            lines = [ln.split("\r")[-1] for ln in raw.splitlines()]  # thanh tiến độ tqdm dùng \r
            log = "\n".join(ln for ln in lines if ln.strip())[-6000:]
            stats, running = None, False
            if args.container:
                r = subprocess.run(["docker", "stats", "--no-stream", "--format", "{{.CPUPerc}}|{{.MemUsage}}",
                                    args.container], capture_output=True, text=True, timeout=10)
                if r.returncode == 0 and r.stdout.strip():
                    cpu, mem = r.stdout.strip().split("|")
                    stats, running = {"cpu": cpu, "mem": mem}, True
            body = {"events": events, "log": log, "stats": stats, "container_running": running,
                    "now": time.time(), "planned": args.planned}
            return self.send(200, json.dumps(body).encode(), "application/json")
    return H


def main() -> None:
    ap = argparse.ArgumentParser(description="Trang theo dõi train DeBERTa")
    ap.add_argument("--progress", default="data/models/curve-xsmall/progress.jsonl")
    ap.add_argument("--log", help="file log của lệnh train (để xem đuôi log)")
    ap.add_argument("--container", help="tên container train (để xem CPU/RAM)")
    ap.add_argument("--planned", type=int, help="tổng số lần chạy dự kiến")
    ap.add_argument("--port", type=int, default=8765)
    args = ap.parse_args()
    print(f"Mở http://localhost:{args.port}")
    ThreadingHTTPServer(("127.0.0.1", args.port), make_handler(args)).serve_forever()


if __name__ == "__main__":
    main()
