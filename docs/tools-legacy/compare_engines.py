"""Compare source-linked Dieza events with an Audiveris MusicXML result."""
import argparse
import json
import zipfile
from collections import Counter
from fractions import Fraction
from pathlib import Path
from xml.etree import ElementTree as ET

from app.custom_omr.solve import UnresolvedMeasure, solve_measure


def audiveris_events(path):
    with zipfile.ZipFile(path) as archive:
        files = [name for name in archive.namelist()
                 if name.endswith(('.xml', '.musicxml')) and not name.startswith('META-INF/')]
        if len(files) != 1:
            raise ValueError(f'Expected one score XML in {path}, found {files}')
        root = ET.fromstring(archive.read(files[0]))
    result = {}
    for part_index, part in enumerate(root.findall('part')):
        divisions = 1
        for measure_index, measure in enumerate(part.findall('measure'), 1):
            cursor = Fraction(0)
            prior_onset = {}
            events = Counter()
            for child in measure:
                if child.tag == 'attributes':
                    divisions = int(child.findtext('divisions') or divisions)
                elif child.tag == 'backup':
                    cursor -= Fraction(int(child.findtext('duration')), divisions)
                elif child.tag == 'forward':
                    cursor += Fraction(int(child.findtext('duration')), divisions)
                elif child.tag == 'note':
                    duration = Fraction(int(child.findtext('duration') or 0), divisions)
                    voice = int(child.findtext('voice') or 1)
                    onset = prior_onset.get(voice, cursor) if child.find('chord') is not None else cursor
                    prior_onset[voice] = onset
                    pitch = child.find('pitch')
                    if pitch is not None:
                        key = (part_index * 2 + voice, onset, duration,
                               pitch.findtext('step'), int(pitch.findtext('alter') or 0),
                               int(pitch.findtext('octave')))
                        events[key] += 1
                    if child.find('chord') is None:
                        cursor += duration
            result[measure_index] = result.get(measure_index, Counter()) + events
    return result


def compare(evidence, profile, mxl):
    theirs = audiveris_events(mxl)
    def detail(items):
        return [{'voice': key[0], 'onset': str(key[1]), 'duration': str(key[2]),
                 'pitch': f'{key[3]}{("#" if key[4] == 1 else "b" if key[4] == -1 else "")}{key[5]}',
                 'count': count}
                for key, count in sorted(items.items())]
    rows = []
    for number in range(1, evidence['measure_count'] + 1):
        try:
            score = solve_measure(evidence, profile, number)
        except UnresolvedMeasure as exc:
            rows.append({'measure': number, 'status': 'dieza_unresolved', 'reason': str(exc)})
            continue
        ours = Counter()
        for voice in score.parts[0].measures[0].voices:
            for event in voice.events:
                key = (voice.number, event.onset, event.duration,
                       event.pitch.step, event.pitch.alter, event.pitch.octave)
                ours[key] += 1
        missing = ours - theirs.get(number, Counter())
        extra = theirs.get(number, Counter()) - ours
        rows.append({'measure': number, 'status': 'agreement' if not missing and not extra else 'disagreement',
                     'dieza_notes': sum(ours.values()), 'audiveris_notes': sum(theirs.get(number, Counter()).values()),
                     'missing_in_audiveris': sum(missing.values()), 'extra_in_audiveris': sum(extra.values()),
                     'missing_events': detail(missing), 'extra_events': detail(extra)})
    return rows


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('evidence', type=Path)
    parser.add_argument('profile', type=Path)
    parser.add_argument('mxl', type=Path)
    args = parser.parse_args()
    print(json.dumps(compare(json.loads(args.evidence.read_text()),
                             json.loads(args.profile.read_text()), args.mxl),
                     ensure_ascii=False, indent=2))
