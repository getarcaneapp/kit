package convert_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"kit.getarcane.app/docker/convert"
)

// summarizeCommands renders each parsed command as its mapped flags
// ("name=value") followed by the image and command arguments.
func summarizeCommands(commands []convert.RunCommand) [][]string {
	out := make([][]string, 0, len(commands))
	for _, cmd := range commands {
		var summary []string
		for _, flag := range cmd.Flags {
			summary = append(summary, flag.Name+"="+flag.Value)
		}
		summary = append(summary, cmd.Image)
		out = append(out, append(summary, cmd.Command...))
	}
	return out
}

func TestParseSplitsStatements(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  [][]string
	}{
		{name: "newline", input: "docker run --name one alpine\ndocker run --name two busybox", want: [][]string{{"name=one", "alpine"}, {"name=two", "busybox"}}},
		{name: "crlf", input: "docker run alpine\r\ndocker run busybox\r\n", want: [][]string{{"alpine"}, {"busybox"}}},
		{name: "and", input: "docker run alpine && docker run busybox", want: [][]string{{"alpine"}, {"busybox"}}},
		{name: "or", input: "docker run alpine || docker run busybox", want: [][]string{{"alpine"}, {"busybox"}}},
		{name: "pipe", input: "docker run alpine | docker run busybox", want: [][]string{{"alpine"}, {"busybox"}}},
		{name: "background", input: "docker run -d alpine & docker run busybox", want: [][]string{{"detach=true", "alpine"}, {"busybox"}}},
		{name: "semicolon without spaces", input: "docker run alpine;docker run busybox", want: [][]string{{"alpine"}, {"busybox"}}},
		{name: "operators inside quotes stay in the argument", input: "docker run alpine sh -c 'echo a; echo b && c'", want: [][]string{{"alpine", "sh", "-c", "echo a; echo b && c"}}},
		{name: "comment after multiline", input: "docker run alpine 'one\ntwo' # 'ignore\ndocker run nginx", want: [][]string{{"alpine", "one\ntwo"}, {"nginx"}}},
		{name: "escaped double quote", input: "docker run alpine \"one\\\"\ntwo\"", want: [][]string{{"alpine", "one\"\ntwo"}}},
		{name: "multiline substitutions", input: "docker run alpine $(echo\nabc) `echo\nxyz`", want: [][]string{{"alpine", "$(echo\nabc)", "`echo\nxyz`"}}},
		{name: "quoted real newline", input: "docker run -e 'X=a\nb' alpine", want: [][]string{{"environment=X=a\nb", "alpine"}}},
		{name: "line continuation", input: "docker run \\\n  --name web \\\n  alpine", want: [][]string{{"name=web", "alpine"}}},
		{name: "trailing comment", input: "docker run alpine # start it", want: [][]string{{"alpine"}}},
		{name: "leading comment line", input: "# header\ndocker run alpine", want: [][]string{{"alpine"}}},
		{name: "hash inside a word", input: "docker run --label a#b alpine", want: [][]string{{"labels=a#b", "alpine"}}},
		{name: "hash inside quotes", input: "docker run -e 'X=a # b' alpine", want: [][]string{{"environment=X=a # b", "alpine"}}},
		{name: "trailing operator", input: "docker run alpine;", want: [][]string{{"alpine"}}},
		{name: "leading operator", input: "; docker run alpine", want: [][]string{{"alpine"}}},
		{name: "doubled operator", input: "docker run alpine;; docker run busybox", want: [][]string{{"alpine"}, {"busybox"}}},
		{
			name:  "long bool flags honour explicit values",
			input: "docker run --privileged=false --read-only=true --init=0 --rm=FALSE alpine",
			want:  [][]string{{"privileged=false", "read_only=true", "init=false", "rm=false", "alpine"}},
		},
		{name: "short cluster with port", input: "docker run -itp 8080:80 nginx", want: [][]string{{"interactive=true", "tty=true", "ports=8080:80", "nginx"}}},
		{name: "attached port", input: "docker run -dp8080:80 nginx", want: [][]string{{"detach=true", "ports=8080:80", "nginx"}}},
		{
			name:  "service options",
			input: "docker service create --replicas 3 --constraint node.role==worker nginx",
			want:  [][]string{{"ignored=--replicas=3", "ignored=--constraint=node.role==worker", "nginx"}},
		},
		{name: "short equals separator", input: "docker run -p=8080:80 -e=KEY=a=b nginx", want: [][]string{{"ports=8080:80", "environment=KEY=a=b", "nginx"}}},
		{name: "short hostname", input: "docker run -h web alpine", want: [][]string{{"hostname=web", "alpine"}}},
		{name: "unknown long flag keeps the image", input: "docker run --publish-all --made-up nginx", want: [][]string{{"ignored=--publish-all", "ignored=--made-up", "nginx"}}},
		{name: "unsupported value flags skip their value", input: "docker run --memory-swap 1g -c 512 nginx", want: [][]string{{"ignored=--memory-swap=1g", "ignored=-c 512", "nginx"}}},
		{name: "non-ascii before operator", input: "docker run --label note=héllo✓ alpine;docker run busybox", want: [][]string{{"labels=note=héllo✓", "alpine"}, {"busybox"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commands, err := convert.Parse(tt.input)
			if err != nil {
				t.Fatalf("Parse returned error: %v", err)
			}
			got := summarizeCommands(commands)
			if !slices.EqualFunc(got, tt.want, slices.Equal) {
				t.Fatalf("Parse = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseRejectsRedirectionsAndBadQuoting(t *testing.T) {
	for _, input := range []string{
		"docker run --unknown value nginx",
		"docker run alpine > out.log",
		"docker run alpine 2>&1",
		"docker run alpine &> out.log",
		"docker run alpine < in",
		"docker run -e 'X=1 alpine",
		"docker run --privileged=maybe alpine",
	} {
		t.Run(input, func(t *testing.T) {
			_, err := convert.Parse(input)
			if !errors.Is(err, convert.ErrParse) {
				t.Fatalf("Parse error = %v, want ErrParse", err)
			}
		})
	}
}

func TestParseBareDashIsIgnored(t *testing.T) {
	commands, err := convert.Parse("docker run - nginx")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := summarizeCommands(commands), [][]string{{"ignored=-", "nginx"}}; !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
}

func BenchmarkMultilineCommand(b *testing.B) {
	input := "docker run alpine echo '" + strings.Repeat("abcdefghij\n", 400) + "'"
	for b.Loop() {
		if _, err := convert.Parse(input); err != nil {
			b.Fatal(err)
		}
	}
}
