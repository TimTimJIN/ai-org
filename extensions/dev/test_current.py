import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import current


class PointerTest(unittest.TestCase):
    def test_release(self):
        with tempfile.TemporaryDirectory() as tmp:
            base = Path(tmp).resolve()
            root = base / 'current'
            root.mkdir()
            (root / 'location.json').write_text(json.dumps(dict(data=tmp, project=str(base))))
            pointer = base / 'ai-org-home.txt'
            for bad in ['../v1.0.0', str(base / 'dev'), str(base / 'v2.0.0')]:
                pointer.write_text(bad, encoding='utf-8')
                with self.assertRaises((ValueError, OSError)):
                    current.resolve(root)
            for tag in ('v1.0.0', 'v1.0.1-rc.1'):
                target = base / tag / 'extensions' / 'dev' / 'dev.py'
                target.parent.mkdir(parents=True)
                target.touch()
                pointer.write_text(str(base / tag), encoding='utf-8')
                self.assertEqual(current.resolve(root)[0], target)
            args = ['finish', '--project', str(base)]
            with patch('current.subprocess.run') as run:
                run.return_value.returncode = 0
                current.launch(root, args)
                self.assertEqual(run.call_count, 1)
                (root / 'ready.json').touch()
                current.launch(root, args)
                self.assertEqual(run.call_count, 3)
                self.assertEqual(run.call_args.args[0][1], 'routine')
                current.launch(root, args + ['--skip-check'])
                current.launch(root, ['finish', '--project', str(root)])
                run.return_value.returncode = 1
                self.assertEqual(current.launch(root, args), 1)
                self.assertEqual(run.call_count, 6)
