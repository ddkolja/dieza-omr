"""App Store Connect API helper: call(method, path, body) with the team key in ~/.appstoreconnect/private_keys."""
import json, time, urllib.error, urllib.request
import jwt
KEY_ID, ISSUER = '2R3LMBM7F5', '9ef69ea6-78e3-4fb0-89d5-a48f0583c2c8'
KEY = open(f'/Users/nikolai/.appstoreconnect/private_keys/AuthKey_{KEY_ID}.p8').read()


def call(method, path, body=None):
    t = jwt.encode({'iss': ISSUER, 'iat': int(time.time()), 'exp': int(time.time()) + 900, 'aud': 'appstoreconnect-v1'},
                   KEY, algorithm='ES256', headers={'kid': KEY_ID})
    r = urllib.request.Request('https://api.appstoreconnect.apple.com' + path, method=method,
                               data=json.dumps(body).encode() if body else None,
                               headers={'Authorization': 'Bearer ' + t, 'Content-Type': 'application/json'})
    try:
        with urllib.request.urlopen(r) as x:
            d = x.read()
            return json.loads(d) if d else {}
    except urllib.error.HTTPError as e:
        return {'http': e.code, 'err': e.read().decode()[:800]}
