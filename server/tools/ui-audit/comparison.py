"""Локальная сверка экспорта OpenPencil, снимков Playwright и лабораторных метрик."""
import hashlib
import json
from pathlib import Path
import argparse

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('root', type=Path)
parser.add_argument('capture')
parser.add_argument('lab')
parser.add_argument('prior', nargs='?')
parser.add_argument('--repeat')
args = parser.parse_args()
root, capture, lab, prior = args.root, args.capture, args.lab, args.prior
def read(name):
    return json.loads((root / name).read_text())
def rows(folder):
    lines = (root / folder / 'results.jsonl').read_text().splitlines()
    result = {x['key']:x for x in map(json.loads, lines)}
    if len(result) != 344 or len(lines) != 344:
        raise ValueError(folder)
    return result

manifest = read('manifest.json')
catalog = json.loads(Path(__file__).with_name('screens.json').read_text())
if manifest['file'] != catalog['source']:
    raise ValueError('Версия OpenPencil не совпадает с реестром')
photos, metrics = rows(capture), rows(lab)
clips = root/'clipping.jsonl'
clipped = {row['key']:row for row in map(json.loads,clips.read_text().splitlines())} if clips.exists() else {}
previous = {}
if prior:
    previous = {c['name']: c for c in read('diff-'+prior+'/report.json')['cases']}
if args.repeat:
    if (root / args.repeat).resolve() == (root / capture).resolve():
        raise ValueError('Нужен независимый повторный запуск')
    repeated = rows(args.repeat)
    if repeated.keys() != photos.keys() or any(r['errors'] for r in repeated.values()):
        raise ValueError('Ошибки при повторной съёмке')
items = []
for case in read('diff-'+capture+'/report.json')['cases']:
    key = case['name'].removesuffix('.png')
    idx, profile = key.split('-')
    page = manifest['boards'][int(idx)-1]
    reference = page[profile]
    if reference['sha256'] != case.get('expectedSHA256'):
        raise ValueError(key)
    if 'actualSHA256' in case and hashlib.sha256((root / capture / case['name']).read_bytes()).hexdigest() != case['actualSHA256']:
        raise ValueError('Снимок обновлён после сравнения '+key)
    stable = None
    if args.repeat:
        stable = hashlib.sha256((root / args.repeat / case['name']).read_bytes()).hexdigest() == case.get('actualSHA256')
    before = previous.get(case['name'])
    if prior and (not before or before.get('expectedSHA256') != reference['sha256']):
        raise ValueError('Изменился исходный макет '+key)
    widths = (repeated[key] if args.repeat else photos[key]).get('widths', [])
    items.append(dict(widths=widths, stable=stable, previous=before['differentPixels'] if before else None,key=key,title=page['title'],group=page['group'],width=reference['width'],
                      height=reference['height'],count=case['differentPixels'],error=case.get('error'),
                      clipped=clipped.get(key), preview=(root/'preview'/case['name']).exists(),
                      capture=photos[key]['errors'],lab=metrics[key]['errors'],metrics=metrics[key].get('metrics'),
                      loopback=metrics[key].get('loopbackOnline',False),alerts=photos[key].get('alerts',[])))
if len(items)!=344 or len({i['key'] for i in items})!=344:
    raise ValueError('Неполная сверка')
lh = 'lighthouse-' + lab.removeprefix('metrics-')
if not (root / lh / 'summary.json').exists():
    lh = 'lighthouse'
data = dict(items=items, folder=capture, labFolder=lab, lighthouseFolder=lh, lighthouse=read(lh+'/summary.json'), currentLab=lab=='metrics-'+capture, repeat=args.repeat)
template = Path(__file__).with_name('comparison.html').read_text()
(root/'Сверка.html').write_text(template.replace('/*DATA*/',json.dumps(data,ensure_ascii=False).replace('<',r'\u003c')))
