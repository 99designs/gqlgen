package fmt

import "errors"

func Error(text string) error { return errors.New(text) }
