package main

import (
	"os"
	"strings"
	"testing"
)

// A stricter filter must not strand a run that an older version prepared.
func TestFinishOlderRun(t *testing.T) {
	isolated(t)
	r := newRun(t, "*review")
	r.Packet = strings.Replace(r.Packet, "review text", "sk_live_"+strings.Repeat("aB3", 8), 1)
	r.Hash = hash([]byte(r.Packet))
	must(t, r.save())
	if _, release, err := openRun(r.ID); err == nil {
		release()
		t.Fatal("reopened material that now looks sensitive")
	}
	must(t, finishRun(r.ID))
	if _, err := os.Stat(runDir(r.ID)); !os.IsNotExist(err) {
		t.Fatal("run directory survived finish", err)
	}
}

// Every value is generated here. None is a real credential.
func TestCredentialFormats(t *testing.T) {
	r := strings.Repeat
	for name, text := range map[string]string{
		"Anthropic":           "sk-ant-api03-" + r("aB3", 12),
		"OpenAI":              "sk-proj-" + r("aB3", 12),
		"GitHub":              "ghp_" + r("aB3", 12),
		"AWS ID":              "AKIA" + r("Z", 16),
		"AWS secret, quoted":  `aws_secret_access_key = "` + r("aB3/", 10) + `"`,
		"AWS secret, ini":     "[default]\naws_secret_access_key = " + r("aB3/", 10) + "\n",
		"secret key":          `SECRET_KEY = "` + r("x9", 20) + `"`,
		"secret key base":     "SECRET_KEY_BASE=" + r("x9", 20),
		"token":               `token = "` + r("x9", 12) + `"`,
		"JSON token":          `{"refreshToken": "` + r("x9", 12) + `"}`,
		"dotenv password":     "DB_PASSWORD=" + r("x9", 8),
		"short dotenv":        "export ADMIN_PASSWORD=hunter2hunter2",
		"YAML password":       "db:\n  password: " + r("x9", 8) + "\r\n",
		"YAML with comment":   "password: " + r("x9", 8) + " # rotate",
		"database URL":        "postgres://app:" + r("x9", 8) + "@db.internal/prod",
		"password in web URL": "https://ci:" + r("x9", 8) + "@git.corp.net/x.git",
		"Slack":               "xoxb-1234567890-" + r("aB3", 8),
		"Slack webhook":       "https://hooks.slack.com/services/T00000000/B00000000/" + r("aB3", 8),
		"Google":              "AIza" + r("aB3", 12)[:35],
		"Stripe":              "sk_live_" + r("aB3", 8),
		"Stripe restricted":   "rk_test_" + r("aB3", 8),
		"GitLab":              "glpat-" + r("aB3", 7),
		"Hugging Face":        "hf_" + r("aB3", 12),
		"npm":                 "//registry.npmjs.org/:_authToken=npm_" + r("aB3", 12),
		"JWT":                 "eyJhbGciOiJIUzI1NiJ9." + r("eyJ", 10) + "." + r("aB3", 12),
		"private key":         "-----BEGIN PRIVATE KEY-----",
		"quoted password":     `password = "` + r("x9", 8) + `"`,
		"no digits":           `password="abcdefghijklmnop"`,
	} {
		if !sensitive(text) {
			t.Error("missed", name)
		}
	}
	for name, text := range map[string]string{
		"form field":        `<input type="password" name="password">`,
		"short fixture":     `password = "hunter2"`,
		"field reference":   "secret = config.secret2024",
		"environment":       "const token = process.env.API_TOKEN_2024;",
		"call":              "password = read_password_v2()",
		"type":              "token: string\npassword: str = None\n",
		"counts":            "max_tokens = 100000\ntoken_limit: 4096000000000\n",
		"tokenizer":         "TOKENIZER=cl100k_base\ntokenizer: o200k_base_2024_08\n",
		"identifier":        "token = next_page_token2\n",
		"shell reference":   "DB_PASSWORD=${DB_PASSWORD_2024}\nTOKEN=$(cat token123)\n",
		"secret name":       "secretName: my-app-secrets-2024\n",
		"placeholder":       `token = "<your-token-goes-here-1234>"`,
		"example token":     `token = "example-token-1234567890"`,
		"plain URL":         "https://example.com:8080/a@b postgres://localhost:5432/test",
		"local database":    "postgres://postgres:postgres123@localhost:5432/test",
		"documentation URL": "https://user:password123@example.com/path",
		"URL variables":     "postgres://$USER:$PASS1234@db postgres://{user}:{pass12345}@db",
		"checksum":          "sha256: " + r("ab12", 16),
		"SRI":               `"integrity": "sha512-` + r("aB3", 20) + `"`,
		"kebab case":        "mask-sk_live-region hf_hub_download npm_config_registry",
		"working directory": "export PWD=/srv/app1/current\n",
		"base64 word":       "eyJ is how a JSON object starts in base64",
		"bearer docs":       "Bearer authentication is tested.",
	} {
		if sensitive(text) {
			t.Error("blocked harmless", name)
		}
	}
}
