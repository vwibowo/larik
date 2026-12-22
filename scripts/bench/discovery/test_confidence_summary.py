import json
import copy
import unittest
from summarize_confidence import summarize, incomplete_finders, paired_bootstrap, expected_answer

TASKS = ('filename-inventory','discover-and-read','absent-filename','known-path-read','content-search','listing-limit-recovery')

def fixture():
    rows=[]
    for task in TASKS:
        for rep in (1,2):
            for i,arm in enumerate(('bash-only','bash-plus-find')):
                rows.append(dict(task=task,repetition=rep,arm=arm,seconds=10 if i==0 else 8,
                    correct=True,reply=json.dumps(expected_answer(task)),workspace_unchanged=True,first_in_pair=(rep%2==1) != bool(i),
                    input_tokens=100 if i==0 else 80,cached_tokens=0,output_tokens=0,
                    model_requests=2,bash_calls=1,find_calls=0,find_executed=0,
                    tool_result_bytes=10,estimated_usd=0.001,commands=[],tool_results=[]))
    return dict(suite='confidence',repetitions=2,rows=rows)

class SummaryTests(unittest.TestCase):
    def test_known_reduction_and_degenerate_interval(self):
        s=summarize(fixture())
        for key in ('time','tokens'):
            self.assertAlmostEqual(s[key]['reduction_percent'],20)
            for bound in s[key]['bootstrap_95_percent_interval']:
                self.assertAlmostEqual(bound,20)
        self.assertEqual(s['arms']['bash-only']['total_input_output_tokens'],1200)
    def test_rejects_invalid_inputs(self):
        original=fixture()
        for kind in ('missing','duplicate','rep','odd','suite','order','reply'):
            d=copy.deepcopy(original)
            if kind=='missing':d['rows'].pop()
            if kind=='duplicate':d['rows'][-1]=d['rows'][0]
            if kind=='rep':d['rows'][0]['repetition']=99
            if kind=='odd':d['repetitions']=3
            if kind=='suite':d['suite']='pilot'
            if kind=='reply':d['rows'][0]['reply']='[]'
            if kind=='order':d['rows'][0]['first_in_pair']=not d['rows'][0]['first_in_pair']
            with self.subTest(kind=kind),self.assertRaises(ValueError):summarize(d)
    def test_only_counts_finder_json(self):
        row=dict(commands=['bash: {}','find_files: {}'],tool_results=[dict(text='{"complete":false}'),dict(text='{ "complete": false }')])
        self.assertEqual(incomplete_finders(row),1)
        row['tool_results'].pop()
        with self.assertRaises(ValueError):incomplete_finders(row)
    def test_pairs_are_resampled_together(self):
        groups={'one':[(dict(seconds=n,first_in_pair=bool(n%2)),dict(seconds=n*0.8)) for n in (1,2,3,4)]}
        s=paired_bootstrap(groups,lambda r:r['seconds'],iterations=100)
        for bound in s['bootstrap_95_percent_interval']:self.assertAlmostEqual(bound,20)

if __name__=='__main__':unittest.main()
