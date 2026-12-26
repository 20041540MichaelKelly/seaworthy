// SPDX-License-Identifier: MIT

package policy

import "testing"

func TestWhatAPythonProjectNeeds(t *testing.T) {
	const p = "[project]\nname = \"x\"\n"
	for _, c := range []struct {
		files map[string]string
		want  string
	}{
		{map[string]string{"pyproject.toml": p + "[dependency-groups]\ndev = [\"ruff\"]\ntests = [\n  \"pytest\",\n]\ndocs = [\"sphinx\"]\n"}, "--group tests -e ."},
		{map[string]string{"pyproject.toml": p + "[dependency-groups]\ndev = [\"pytest\"]\n"}, "--group dev -e ."},
		{map[string]string{"pyproject.toml": p + "[project.optional-dependencies]\ntest = [\"pytest\"]\nhttp2 = [\"h2\"]\n"}, "-e '.[test]'"},
		{map[string]string{"pyproject.toml": p + "optional-dependencies.tests = [\n \"pytest\",\n]\n"}, "-e '.[tests]'"},
		{map[string]string{"pyproject.toml": p + "[tool.poetry.group.dev.dependencies]\npytest = \"^8.1\"\nold = \"^0.4.2\"\nx = { version = \">=2,<3\", extras = [\"a\", \"b\"] }\nmine = { path = \"../mine\" }\nany = \"*\"\nmypy = \"~1.2.3\"\npin = \"1.2\"\n[tool.other]\nz = \"1\"\n"},
			"'pytest>=8.1,<9' 'old>=0.4.2,<0.5' 'x[a,b]>=2,<3' 'any' 'mypy>=1.2.3,<1.3' 'pin==1.2' -e ."},
		{map[string]string{"setup.py": "", "setup.cfg": "[options.extras_require]\ntesting =\n    pytest\n"}, "-e '.[testing]'"},
		{map[string]string{"requirements/tests.txt": "pytest", "requirements/tests.in": "pytest", "requirements.txt": "x"}, "-r requirements.txt -r requirements/tests.txt"},
		{map[string]string{"pyproject.toml": "[tool.ruff]\ntest = [\"a\"]\n"}, ""},
		{map[string]string{"package.json": "{}"}, ""},
	} {
		show := func(f string) ([]byte, bool) { s, ok := c.files[f]; return []byte(s), ok }
		if got := InstallPython(show).Args; got != c.want {
			t.Errorf("%v: %q, want %q", c.files, got, c.want)
		}
	}
	files := map[string]string{"uv.lock": "", "pyproject.toml": p + "[dependency-groups]\ntests = [\"pytest\"]\n[project.optional-dependencies]\ntest = [\"x\"]\n"}
	if got := InstallPython(func(f string) ([]byte, bool) { s, ok := files[f]; return []byte(s), ok }).Locked; got != "sync --group tests --extra test" {
		t.Errorf("locked: %q", got)
	}
	for want, files := range map[bool]map[string]string{
		true:  {"pyproject.toml": p, "tests/__init__.py": ""},
		false: {"pyproject.toml": p},
	} {
		if got := pytest(func(f string) ([]byte, bool) { s, ok := files[f]; return []byte(s), ok }); got != want {
			t.Errorf("%v: %v", files, got)
		}
	}
}
