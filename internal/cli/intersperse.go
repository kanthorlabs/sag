package cli

import "flag"

func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positionals []string
	for len(args) > 0 {
		if args[0] == "--" {
			positionals = append(positionals, args[1:]...)
			break
		}
		if !looksLikeFlag(args[0]) {
			positionals = append(positionals, args[0])
			args = args[1:]
			continue
		}
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
	}
	return positionals, nil
}

func looksLikeFlag(s string) bool {
	return len(s) > 1 && s[0] == '-'
}
