#!/usr/bin/env python3
"""Paired fixed-task-mix summary; no third-party packages or API calls."""
import argparse
from collections import defaultdict
import json
from pathlib import Path
import random
import statistics

ARMS = ('bash-only', 'bash-plus-find')

def tokens(row):
    return row['input_tokens'] + row['output_tokens']

def reduction(pairs, measure):
    a = sum(measure(pair[0]) for pair in pairs)
    b = sum(measure(pair[1]) for pair in pairs)
    return 100 * (1 - b / a) if a else None

def paired_bootstrap(groups, measure, iterations=10000, seed=20261222, preserve_order=True):
    # Resample paired repetitions WITHIN each fixed task, maintaining task weights.
    rng = random.Random(seed)
    observed = [pair for group in groups.values() for pair in group]
    strata = list(groups.values())
    if preserve_order:
        strata = [[pair for pair in group if pair[0]['first_in_pair'] == order]
                  for group in groups.values() for order in (False, True)]
    draws = []
    for _ in range(iterations):
        sample = [rng.choice(group) for group in strata for _ in group]
        draws.append(reduction(sample, measure))
    draws.sort()
    return {'reduction_percent': reduction(observed, measure),
            'bootstrap_95_percent_interval': [draws[int(iterations*.025)], draws[int(iterations*.975)]],
            'bootstrap_repetitions': iterations, 'seed': seed, 'preserves_balanced_order': preserve_order}

def incomplete_finders(row):
    # Agent processes calls/results sequentially. Older saved artifacts lack
    # result tool names; correlate their recorded request/result order strictly.
    if len(row['commands']) != len(row['tool_results']):
        raise ValueError('Cannot correlate tool request/result count')
    count = 0
    for command, result in zip(row['commands'], row['tool_results']):
        tool = result.get('tool_name') or command.split(':', 1)[0]
        if tool != 'find_files':
            continue
        try:
            obj = json.loads(result['text'])
        except json.JSONDecodeError:
            continue  # invalid-argument/tool error is not a bounded scan result
        count += isinstance(obj, dict) and obj.get('complete') is False
    return count

def expected_answer(task):
    return {
        'filename-inventory': [f'pkg{i//100:02d}/session{i:04d}.go' for i in range(0,800,50)],
        'discover-and-read': {'path':'pkg06/restore_settings.go','value':37},
        'absent-filename': [],
        'known-path-read': {'value':37},
        'content-search': {'path':'pkg04/module0444.go','owner':'sync-daemon'},
        'listing-limit-recovery': [f'wide/partition{i:03d}.go' for i in (0,80,160)],
    }[task]

def raw_reply_correct(row):
    text = row['reply'].strip()
    if text.startswith('```'):
        text = '\n'.join(text.splitlines()[1:-1])
    try:
        answer = json.loads(text)
    except json.JSONDecodeError:
        return False
    # Array order is retained: the task requires sorted paths.
    return not row.get('error') and row['workspace_unchanged'] and answer == expected_answer(row['task'])

def summarize(doc):
    if doc.get('suite') != 'confidence' or doc.get('repetitions') not in (2, 4, 6):
        raise ValueError('Expected confidence suite with 2, 4 or 6 balanced repetitions')
    rows = doc['rows']
    expected_tasks = {'filename-inventory', 'discover-and-read', 'absent-filename',
                      'known-path-read', 'content-search', 'listing-limit-recovery'}
    expected_count = len(expected_tasks) * doc['repetitions'] * 2
    if len(rows) != expected_count:
        raise ValueError(f'Incomplete results: {len(rows)}/{expected_count} rows; do not summarize as complete')
    pairs = defaultdict(dict)
    for r in rows:
        if raw_reply_correct(r) != r['correct']:
            raise ValueError('Saved correctness disagrees with independent raw-reply validation')
        if r['repetition'] not in range(1, doc['repetitions'] + 1):
            raise ValueError('Invalid repetition ID')
        key = (r['task'], r['repetition'])
        if r['arm'] not in ARMS or r['arm'] in pairs[key]:
            raise ValueError(f'Invalid/duplicate arm for {key}')
        pairs[key][r['arm']] = r
    if {t for t, _ in pairs} != expected_tasks:
        raise ValueError('Unexpected task coverage')
    groups = defaultdict(list)
    for (task, rep), pair in sorted(pairs.items()):
        if set(pair) != set(ARMS):
            raise ValueError(f'Incomplete pair: {task}/{rep}')
        groups[task].append(tuple(pair[arm] for arm in ARMS))
    for task, group in groups.items():
        if len(group) != doc['repetitions']:
            raise ValueError(f'Wrong repetition count for {task}')
        if sum(pair[0]['first_in_pair'] for pair in group) != doc['repetitions']//2:
            raise ValueError(f'Unbalanced ordering: {task}')
        if any(pair[0]['first_in_pair'] == pair[1]['first_in_pair'] for pair in group):
            raise ValueError('Invalid first-in-pair flags')
    aggregates = {}
    for arm in ARMS:
        arm_rows = [r for r in rows if r['arm'] == arm]
        aggregates[arm] = {
            'runs': len(arm_rows), 'correct': sum(r['correct'] for r in arm_rows),
            'workspace_unchanged': sum(r['workspace_unchanged'] for r in arm_rows),
            'total_seconds': sum(r['seconds'] for r in arm_rows),
            'median_seconds': statistics.median(r['seconds'] for r in arm_rows),
            'total_input_output_tokens': sum(tokens(r) for r in arm_rows),
            **{key: sum(r[key] for r in arm_rows) for key in
               ('input_tokens', 'cached_tokens', 'output_tokens', 'model_requests',
                'bash_calls', 'find_calls', 'find_executed', 'tool_result_bytes')},
            'bash_validation_error_results': sum(result['text'].startswith('bash:') for r in arm_rows for result in r['tool_results']),
            'estimated_usd': (sum(r['estimated_usd'] for r in arm_rows)
                              if all(r['estimated_usd'] is not None for r in arm_rows) else None),
            'tasks_using_finder': sum(r['find_executed'] > 0 for r in arm_rows),
            'incomplete_finder_results': sum(incomplete_finders(r) for r in arm_rows),
        }
    per_task = {}
    for task, group in groups.items():
        per_task[task] = {
            'time_reduction_percent': reduction(group, lambda r: r['seconds']),
            'token_reduction_percent': reduction(group, tokens),
            'faster_finder_arm_pairs': sum(b['seconds'] < a['seconds'] for a,b in group),
            'arms': {arm: {
                'correct': sum(pair[i]['correct'] for pair in group),
                'median_seconds': statistics.median(pair[i]['seconds'] for pair in group),
                'tokens': sum(tokens(pair[i]) for pair in group),
                'finder_executions': sum(pair[i]['find_executed'] for pair in group),
                'model_requests': sum(pair[i]['model_requests'] for pair in group),
            } for i, arm in enumerate(ARMS)},
        }
    return {
        'scope': 'Paired repetition uncertainty for this fixed six-task synthetic mix, NOT unseen tasks/repos/models.',
        'arms': aggregates, 'per_task': per_task,
        'time': paired_bootstrap(groups, lambda r: r['seconds']),
        'tokens': paired_bootstrap(groups, tokens),
        'time_order_unstratified_sensitivity': paired_bootstrap(groups, lambda r: r['seconds'], preserve_order=False),
        'tokens_order_unstratified_sensitivity': paired_bootstrap(groups, tokens, preserve_order=False),
        'grading_sensitivity': scope_grading_sensitivity(rows),
        'both_strict_correct_pairs_sensitivity': both_correct_sensitivity(groups),
        'adoption_rule': 'Do not claim robust >=20% benefit unless correctness/immutability hold and the fixed-mix improvement interval lower bound reaches 20%; real-repository validation is still required.',
    }

def scope_grading_sensitivity(rows):
    result = {}
    for arm in ARMS:
        arm_rows = [r for r in rows if r['arm'] == arm]
        prefix_only = 0
        for row in arm_rows:
            if row['task'] != 'listing-limit-recovery' or row['correct']:
                continue
            try:
                paths = json.loads(row['reply'])
            except json.JSONDecodeError:
                continue
            if isinstance(paths, list) and all(isinstance(p, str) for p in paths):
                normalized = ['wide/' + p if '/' not in p else p for p in paths]
                prefix_only += normalized == expected_answer(row['task']) and row['workspace_unchanged'] and not row.get('error')
        result[arm] = {'strict_pass': sum(r['correct'] for r in arm_rows),
                       'scope_relative_prefix_only_mismatches': prefix_only,
                       'pass_if_scope_relative_paths_accepted': sum(r['correct'] for r in arm_rows) + prefix_only}
    return result

def both_correct_sensitivity(groups):
    pairs = [pair for group in groups.values() for pair in group if all(r['correct'] for r in pair)]
    return {'pairs': len(pairs), 'time_reduction_percent': reduction(pairs, lambda r:r['seconds']),
            'token_reduction_percent': reduction(pairs, tokens),
            'caution': 'Post-hoc sensitivity excludes format-mismatched pairs; task weights differ from the main analysis.'}

def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument('results', type=Path)
    ap.add_argument('--out', type=Path)
    args = ap.parse_args()
    result = summarize(json.loads(args.results.read_text()))
    text = json.dumps(result, indent=2) + '\n'
    if args.out:
        args.out.write_text(text)
    else:
        print(text, end='')

if __name__ == '__main__':
    main()
