package adapter

import "testing"

func TestSummarizeHookText(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "plain prompt",
			input: "  实现神都自动接入  ",
			want:  "实现神都自动接入",
		},
		{
			name:  "orc context and private block",
			input: "[Orca: internal context]\n<<<\nprivate chat content\n>>>\n\nLook around: find what is waiting on your owner and suggest next steps.",
			want:  "Orca 自动化任务：Look around: find what is waiting on your owner and suggest next steps.",
		},
		{
			name:  "command-only prompt",
			input: "`${ORCA_CLI_COMMAND:-orca}` bot chats --json; gh pr list",
			want:  "",
		},
		{
			name:  "control response",
			input: "NO_REPLY",
			want:  "",
		},
		{
			name:  "fenced code is skipped",
			input: "```bash\ngh pr list\n```\n\n检查待处理的代码审查并给出下一步建议。",
			want:  "检查待处理的代码审查并给出下一步建议。",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := summarizeHookText(test.input); got != test.want {
				t.Fatalf("summarizeHookText() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestSummarizeHookTextTruncates(t *testing.T) {
	input := make([]rune, hookSummaryLimit+20)
	for index := range input {
		input[index] = '神'
	}
	got := []rune(summarizeHookText(string(input)))
	if len(got) != hookSummaryLimit+1 || got[len(got)-1] != '…' {
		t.Fatalf("truncated summary length = %d, tail = %q", len(got), string(got[len(got)-1]))
	}
}
