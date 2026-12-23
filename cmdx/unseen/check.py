# usage: check.py OUT...  compares the lines of the examples with what their source says
import json, sys
want = {  # test: kind of the call that must be there, what it receives; None = no such call
 'test_seen': (None, None), 'test_outside_callback': ('a', 'callback'), 'test_undeclared': ('b', None), 'test_method': ('c', None),
 'test_called': ('d', None), 'test_self': ('a', 'test object'), 'test_mock': ('a', 'mock'),
 'TestSeen': (None, None), 'TestHandle': ('a', 'handle'), 'TestHeld': ('a', 'holds a handle'), 'TestCallback': ('a', 'callback'),
 'TestUndeclared': ('b', 'handle'), 'TestCalled': ('d', None)}
got = {}
for f in sys.argv[1:]:
    for l in open(f):
        x = json.loads(l)
        if x['k'] == 'test': got.setdefault(x['name'].split('.')[-1].split('::')[-1], []).extend(x.get('unknowns') or [])
bad = 0
for name, (kind, gets) in want.items():
    us = got.get(name)
    if us is None: bad += 1; print('MISSING', name); continue
    ok = not us if kind is None else any(u['kind'][0] == kind and (gets is None or gets in (u.get('gets') or []) or gets == 'holds a handle' and 'made with a handle' in (u.get('gets') or [])) for u in us)
    if not ok: bad += 1; print('WRONG', name, 'wants', kind, gets, 'has', [(u['kind'], u.get('gets'), u['source']) for u in us])
for name in ('test_outside', 'TestOutside'):
    if any(u.get('gets') for u in got.get(name, [])): bad += 1; print('WRONG', name, got[name])
print('examples:', 'right' if not bad else f'{bad} wrong'); sys.exit(bad > 0)
