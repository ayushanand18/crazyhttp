package http

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
)

func DefaultHttpEncode(ctx context.Context, response interface{}) (headers map[string][]string, body []byte, err error) {
	headers = map[string][]string{
		"Content-Type": {"application/json; charset=utf-8"},
	}

	body, err = GetDefaultSerialization(response)
	if err != nil {
		return headers, body, err
	}

	return headers, body, nil
}

func DefaultHttpDecode(ctx context.Context, r *http.Request) (outgoingContext context.Context, outgoingRequest interface{}, err error) {
	if r.Body == nil || r.Body == http.NoBody {
		return ctx, nil, nil
	}

	// io.EOF means the body was empty, which is a valid request without a
	// payload; every other failure is malformed input.
	if e := json.NewDecoder(r.Body).Decode(&outgoingRequest); e != nil && e != io.EOF {
		return ctx, outgoingRequest, e
	}

	return ctx, outgoingRequest, nil
}

func GetDefaultSerialization(req interface{}) (body []byte, err error) {
	switch v := req.(type) {
	case string:
		body = []byte(v)
	case []byte:
		body = v
	default:
		body, err = json.Marshal(v)
		if err != nil {
			return nil, err
		}
	}

	return body, nil
}
