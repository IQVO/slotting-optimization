package errdesc

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// scrub removes from msg the input that a number or URL cause in err's chain
// quotes: the rejected number, and the URL's query, fragment and userinfo.
func scrub(msg string, err error) string {
	var numErr *strconv.NumError
	if errors.As(err, &numErr) {
		msg = strings.ReplaceAll(msg, numErr.Error(), "invalid number: "+numErr.Err.Error())
	}
	var urlErr *url.Error
	if !errors.As(err, &urlErr) {
		return msg
	}
	if urlErr.Op == "parse" {
		return strings.ReplaceAll(msg, urlErr.Error(), "invalid URL")
	}
	return strings.ReplaceAll(msg, strconv.Quote(urlErr.URL), strconv.Quote(bareURL(urlErr.URL)))
}

// bareURL is raw without its query, fragment and userinfo.
func bareURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "redacted"
	}
	u.RawQuery, u.Fragment, u.User = "", "", nil
	return u.String()
}
