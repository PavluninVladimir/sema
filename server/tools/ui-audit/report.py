# -*- coding: utf-8 -*-
"""Build a standalone HTML report from the audit's JSONL files."""

import argparse
import json
from pathlib import Path


def input_records(path):
    result = []
    for line in path.read_text().splitlines():
        try:
            result.append(json.loads(line))
        except json.JSONDecodeError:
            continue
    return result


args = argparse.ArgumentParser(description=__doc__)
args.add_argument("--out", type=Path, required=True)
args.add_argument("reports", type=Path, nargs="+")
options = args.parse_args()
runs = [{"name": p.stem, "records": input_records(p)} for p in options.reports]
payload = json.dumps(runs, ensure_ascii=False).replace("<", "\\u003c")

page = """<!doctype html>
<html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Карта переходов Сёмы</title>
<style>
*{box-sizing:border-box}body{margin:0;background:#f7f6f1;color:#202524;font:15px/1.5 system-ui,sans-serif}
header,main,.controls{max-width:1450px;margin:auto;padding:20px 30px}
header{padding-top:35px}h1{font-size:clamp(34px,6vw,57px);line-height:1;letter-spacing:-.05em;margin:0 0 12px}
h2{font-size:24px;margin:12px 0}.muted{color:#5d6663}button,input,select{font:inherit}
.controls{display:flex;flex-wrap:wrap;gap:12px;align-items:end}label{display:grid;gap:4px}
select,input,.tile,nav,article{background:white;border:1px solid #dcded7;border-radius:10px}
input,select{padding:9px 10px}.tiles{display:grid;grid-template-columns:repeat(auto-fit,minmax(125px,1fr));gap:10px}
.tile{padding:12px}.tile b{font-size:24px;display:block}.grid{display:grid;grid-template-columns:minmax(220px,310px) minmax(0,1fr);gap:14px;margin-top:18px}
nav,article{padding:14px;min-width:0}nav{max-height:75vh;overflow:auto}nav button{display:block;width:100%;text-align:left;border:0;border-bottom:1px solid #eef0ea;background:white;padding:8px;cursor:pointer;overflow-wrap:anywhere}
nav button.active{background:#e2eee8;color:#184f37}a{color:#15573b}.table{overflow:auto}table{width:100%;border-collapse:collapse;font-size:13px}
th,td{text-align:left;padding:8px;vertical-align:top;border-bottom:1px solid #eceee8;overflow-wrap:anywhere}
td:nth-child(3),td:nth-child(4),td:nth-child(5),td:nth-child(6){white-space:nowrap}.notice{background:#f8edda;padding:9px 12px;border-radius:7px;overflow-wrap:anywhere}
.ok{color:#21624a}.warn{color:#8e5500}.bad{color:#a72922}details{margin:8px 0}summary{cursor:pointer}
@media(max-width:720px){header,main,.controls{padding:15px}.grid{grid-template-columns:1fr}nav{max-height:215px}}
</style></head>
<body><header><h1>Карта переходов Сёмы</h1><p id="subtitle" class="muted"></p></header>
<div class="controls">
<label>Прогон<select id="run"></select></label>
<label>Поиск по экранам<input id="filter" type="search" placeholder="Например, почта"></label>
<label>Переходы<select id="status"><option value="all">Все</option><option value="slow">От 100 мс</option><option value="failed">Ошибки и ограничения</option></select></label>
</div>
<main><div class="tiles" id="totals"></div><div class="grid"><nav id="screens" aria-label="Экраны"></nav><article id="details"></article></div>
<details><summary>Как читать замеры</summary><p>«Клик → показ» включает ожидание сервера, установку экрана и следующие кадры. Длительность события берётся из Event Timing, если браузер записал подходящее событие. Пропущенная запись показана прочерком. «Запрос» показывает сетевое время до получения ответа. «Сервер» показывает обработку в Сёме по заголовку Server-Timing. LCP относится к загрузке документа. По Google хороший полевой INP не превышает 200 мс на 75-м процентиле. Здесь показаны лабораторные взаимодействия и бюджет запроса &lt;100 / 100–200 / &gt;200 мс.</p><p><a href="https://web.dev/articles/vitals">Методика Google Web Vitals</a></p></details>
</main><script id="payload" type="application/json">PAYLOAD</script>
<script>
const runs=JSON.parse(document.getElementById('payload').textContent);
const by=id=>document.getElementById(id);
const text=(tag, value, cls)=>{const el=document.createElement(tag);el.textContent=value??'';if(cls)el.className=cls;return el;};
const states={passed:'пройден',redirect:'другой экран',shared:'общий элемент',disabled:'недоступен',external:'внешняя ссылка',
  'fixture-only':'действие для стенда','not-exposed':'не удалось открыть',obscured:'перекрыт','no-transition':'нет перехода'};
let selected='';
for(const [i,run] of runs.entries()){const opt=text('option',run.name);opt.value=i;by('run').append(opt);}
const stats=ms=>ms!=null?(ms>200?'bad':ms>=100?'warn':'ok'):'';
const serverMs=o=>o.serverTiming?.find(([name])=>name==='total')?.[1];
const greenRate=times=>times.length?times.filter(t=>t<100).length+' из '+times.length:'—';
const ms=x=>x==null?'—':x+' мс';
function draw() {
  const r=runs[Number(by('run').value)]||{records:[]};
  const meta=r.records.find(x=>x.type==='run')||{};
  const final=r.records.find(x=>x.type==='end');
  const pages=r.records.filter(x=>x.type==='screen');
  const rows=r.records.filter(x=>x.type==='click');
  const duration=rows.filter(x=>x.msToPaint!=null);
  const requestTimes=rows.map(x=>x.requestMs).filter(Number.isFinite);
  const serverTimes=rows.map(serverMs).filter(Number.isFinite);
  const visited=new Map(pages.map(x=>[x.from,x]));
  const audited=visited.size;
  for(const click of rows){
    if(click.kind==='link' && ['passed','redirect'].includes(click.status) && click.to && !visited.has(click.to))
      visited.set(click.to,{from:click.to,title:click.label,errors:click.errors,targetOnly:true});
  }
  const progress=!final?'Показаны собранные записи':final.interrupted||final.pending.length?
    'Осталось в очереди '+final.pending.length+(final.interrupted?' и незаконченный экран':''):'Очередь обхода исчерпана';
  by('subtitle').textContent=[meta.live?'Рабочая Сёма':'Тестовые данные', meta.origin, meta.version, meta.device, meta.browser||meta.chrome,
    progress].filter(Boolean).join(' · ');
  by('totals').replaceChildren();
  for(const [name,value] of [['Открытые экраны',visited.size],['Обойдены по элементам',audited],['Клики с замером',duration.length],
       ['Запросы <100 мс',greenRate(requestTimes)],['Сервер <100 мс',greenRate(serverTimes)],
       ['Запросы >200 мс',requestTimes.filter(ms=>ms>200).length],
       ['Без перехода',rows.filter(x=>x.status==='no-transition').length],
       ['Экраны с сообщениями',[...visited.values()].filter(x=>x.errors?.length||x.clientErrors?.length).length]]) {
    const tile=text('div','', 'tile');tile.append(text('b',value), text('span',name));by('totals').append(tile);
  }
  by('screens').replaceChildren();
  const query=by('filter').value.toLowerCase();
  const screens=[...visited.keys()].filter(k=>!query||(k+' '+(visited.get(k).title||'')).toLowerCase().includes(query));
  if(!screens.includes(selected))selected=screens[0]||'';
  for(const address of screens){
    const p=visited.get(address);
    const button=text('button',(p.title&&p.title!==address?p.title+' · ':'')+address,address===selected?'active':'');
    button.onclick=()=>{selected=address;draw();};by('screens').append(button);
  }
  const main=by('details');main.replaceChildren();
  if(!selected){main.append(text('p','Экраны не найдены'));return;}
  main.append(text('h2',selected));
  const p=visited.get(selected);
  if(p.targetOnly)main.append(text('p','Экран открыт по клику. Его собственные поля и ссылки ещё в очереди обхода.','muted'));
  const records=rows.filter(e=>e.from===selected);
  const incoming=rows.filter(e=>e.to===selected);
  const technical=[...(p.clientErrors||[]),...incoming.flatMap(e=>e.clientErrors||[])];
  const errors=new Set([...(p.errors||[]),...incoming.flatMap(e=>e.errors||[]),
    ...technical.map(e=>[e.kind,e.status,e.path,e.text].filter(Boolean).join(' '))]);
  if(errors.size){const box=text('div','', 'notice');box.append(text('strong','Сообщения на экране'));
    for(const error of errors)box.append(text('div',error));main.append(box);}
  const filter=by('status').value;
  const wrapper=text('div','', 'table');const table=text('table');
  const head=text('tr');for(const col of ['Действие','Куда привело','Клик → показ','Запрос','Сервер','Событие','Статус'])head.append(text('th',col));
  table.append(head);
  for(const e of records){
    if(filter==='slow'&&(e.requestMs??0)<100&&(e.msToPaint??0)<100)continue;
    if(filter==='failed'&&['passed','shared'].includes(e.status))continue;
    const line=text('tr');const destination=text('td',e.to||e.expected||'—');
    if(e.to&&visited.has(e.to)&&e.to!==selected){
      const a=text('a',e.to);a.href='#'+encodeURIComponent(e.to);a.onclick=ev=>{ev.preventDefault();selected=e.to;by('filter').value='';draw();};
      destination.replaceChildren(a);
    }
    const action=text('td',e.label);if(e.form)action.append(text('div',e.form,'muted'));
    line.append(action,destination,text('td',ms(e.msToPaint)),text('td',ms(e.requestMs),stats(e.requestMs)),
      text('td',ms(serverMs(e)),stats(serverMs(e))),text('td',ms(e.eventMs)),
      text('td',states[e.status]||e.status));
    table.append(line);
  }
  wrapper.append(table);main.append(wrapper);
}
for(const id of ['run','filter','status'])by(id).addEventListener('input',draw);
draw();
</script></body></html>"""
options.out.write_text(page.replace("PAYLOAD", payload), encoding="utf-8")
