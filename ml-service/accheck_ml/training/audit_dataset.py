"""
Rà chất lượng bộ dữ liệu gộp: vai trò rác, mẫu Missing có vai trò đồng nghĩa, RESOURCE nuốt điều kiện, câu có
điều kiện/phủ định mà thiếu nhãn, câu test cùng khuôn với câu train, phân bố Scope và nhãn Sakuna.
Chạy: python -m accheck_ml.training.audit_dataset (đọc data/processed/*_merged.json)
"""
import json, re, collections, sys
B = json.load(open('data/processed/bio_token_labels_merged.json'))['records']
D = json.load(open('data/processed/hybrid_accheck_dataset_merged.json'))
C = collections.Counter
new = [r for r in B if r['quality'] != 'silver-reviewed']
def sp(r, t): return [s['text'] for s in r['spans'] if s['type'] == t]

# 1. vai trò
roles = C(x for r in new if r['quality']!='synthetic-gold' for x in sp(r,'ROLE'))
odd = [(k,n) for k,n in roles.items() if re.search(r'\b(TRUE|FALSE|NULL|None|N/A)\b', k) or re.search(r'\b(they|he|she|who|anyone|someone|nobody|everyone|people|person|individual|entity|party|parties|attacker|anonymoususer)\b', k, re.I)]
print("1. vai trò đáng ngờ:", len(odd), sorted(odd, key=lambda x:-x[1])[:40])
miss = [x for x in D if x['conflict_label']=='Missing Permission' and x.get('label_method')=='perturbation']
alt = C(x['permission_matrix'][0]['role'] for x in miss)
print("   vai trò thay thế (Missing) phổ biến:", alt.most_common(25))
print("   số vai trò thay thế khác nhau:", len(alt))

# 2. đồng nghĩa
SYN = [{'user','users','member','members','customer','customers','client','clients','visitor','visitors','account holder','end user','end users'},
       {'admin','admins','administrator','administrators','system administrator','sysadmin','superuser'},
       {'staff','staff member','staff members','employee','employees','worker','workers','personnel'},
       {'manager','managers','supervisor','supervisors'},{'doctor','doctors','physician','physicians','clinician','clinicians'},
       {'student','students','learner','learners','pupil'},{'teacher','teachers','instructor','instructors','lecturer','faculty'}]
def grp(r):
    r=r.lower()
    for i,g in enumerate(SYN):
        if r in g or r.split()[-1] in g: return i
    return None
syn_bad=[x for x in miss if grp(x['permission_matrix'][0]['role']) is not None and grp(x['permission_matrix'][0]['role'])==grp(x['notes'].rsplit("vai trò '",1)[-1].rsplit("' trong câu",1)[0])]
print("2. Missing mà vai trò thay thế đồng nghĩa vai trò gốc:", len(syn_bad), "/", len(miss), [ (x['permission_matrix'][0]['role'], x['notes'][-40:]) for x in syn_bad[:5]])

# 3. tài nguyên nuốt điều kiện
CUE = re.compile(r'\b(during|within|unless|only if|if|when|whenever|after|before|except|while|provided|outside|until|once|upon)\b', re.I)
res_cond = [(r['quality'], x) for r in new for x in sp(r,'RESOURCE') if CUE.search(x)]
print("3. RESOURCE chứa từ điều kiện:", len(res_cond), C(q for q,_ in res_cond), [x for _,x in res_cond[:8]])

# 4. thiếu CONDITION / EFFECT
nocond = [r for r in new if CUE.search(r['text']) and not sp(r,'CONDITION')]
print("4a. câu có từ điều kiện nhưng không có CONDITION:", len(nocond), "/", len(new), C(r['quality'] for r in nocond))
for r in nocond[:6]: print("     ", r['quality'], '|', r['text'][:110])
NEG = re.compile(r"\b(not|cannot|can't|never|no one|nobody|prohibited|forbidden|denied|restricted from)\b", re.I)
noeff = [r for r in new if NEG.search(r['text']) and not sp(r,'EFFECT')]
print("4b. câu có phủ định nhưng không có EFFECT:", len(noeff), C(r['quality'] for r in noeff))
for r in noeff[:6]: print("     ", r['quality'], '|', r['text'][:110])

# 5. rò rỉ khuôn mẫu
def tmpl(r):
    t=r['text']
    for s in sorted(r['spans'], key=lambda s:-s['start']):
        t=t[:s['start']]+'<'+s['type']+'>'+t[s['end']:]
    return re.sub(r'\W+',' ',t.lower()).strip()
by=collections.defaultdict(set)
for r in new:
    if r['quality']!='synthetic-gold': by[tmpl(r)].add(r['split'])
test=[r for r in new if r['split']=='test']
leak=[r for r in test if 'train' in by[tmpl(r)]]
print("5. câu test có cùng khuôn với câu train:", len(leak), "/", len(test), C(r['origin'] for r in leak).most_common(6))
for r in leak[:5]: print("     ", r['text'][:100])
# near-dup giữa các mẫu xung đột: cùng câu ở nhiều nhãn chỉ trong cùng split -> ok
# 6. scope
print("6. SCOPE span:", sum(len(sp(r,'SCOPE')) for r in new), "Scope Conflict:", sum(x['conflict_label']=='Scope Conflict' for x in D))
# 7. Sakuna
sk=[x for x in D if x.get('label_method')=='source-verdict']
print("7. Sakuna verdict→label:", C((x['source_verdict'],x['conflict_label']) for x in sk).most_common(14))
# origins in test of conflict dataset
print("   nguồn trong test (xung đột):", C(x['origin'] for x in D if x['split']=='test').most_common(8))
