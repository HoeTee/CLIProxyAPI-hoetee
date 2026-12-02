package helps

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"

	"github.com/MoeForge/moego/json"
	"github.com/MoeForge/moego/ojson"
)

var codexOriginKeySeparators = strings.NewReplacer("-", "", "_", "")

// StripCodexOriginHeaders also accepts source headers before custom header expansion.
func StripCodexOriginHeaders(headers http.Header) {
	for name, values := range headers {
		key := normalizeCodexOriginKey(name)
		switch {
		case codexOriginKey(key):
			delete(headers, name)
		case key == "xcodexturnmetadata":
			clean := make([]string, 0, len(values))
			for _, value := range values {
				if metadata, ok := cleanCodexTurnMetadata(value); ok {
					clean = append(clean, metadata)
				}
			}
			if len(clean) == 0 {
				delete(headers, name)
			} else {
				headers[name] = clean
			}
		}
	}
}

func cleanCodexTurnMetadata(value string) (string, bool) {
	if !json.Valid([]byte(value)) {
		return "", false
	}
	root := ojson.Parse(value)
	if !root.IsObject() {
		return "", false
	}
	doc := ojson.NewDocString(value)
	if err := stripCodexStructuredLocation(doc, root, codexJSONPath{label: "metadata"}, true); err != nil {
		return "", false
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, doc.Bytes()); err != nil {
		return "", false
	}
	return compact.String(), true
}

func normalizeCodexOriginKey(key string) string {
	return strings.ToLower(codexOriginKeySeparators.Replace(key))
}

func codexOriginKey(key string) bool {
	switch key {
	case "forwarded", "xrealip", "xclientip", "trueclientip", "clientip", "xoriginalip",
		"xoriginatingip", "xremoteip", "xclusterclientip", "xazureclientip", "xenvoyexternaladdress",
		"fastlyclientip", "flyclientip", "cfconnectingip", "cfconnectingipv6", "xappengineuserip",
		"xazureclientipaddress", "xproxyuserip", "xoriginalforwardedfor",
		"userlocation", "requestcountry", "xuserlocation", "xcodexuserlocation", "xrequestcountry",
		"cfipcountry", "cfipcity", "cfcountry", "cfcountrycode", "cfcity", "cfregion", "cfregioncode",
		"cftimezone", "cfiplatitude", "cfiplongitude", "xcountry", "xregion", "xcity", "xtimezone",
		"xclientcountry", "xclientregion", "xclientcity", "xclienttimezone", "xclientgeolocation",
		"clientlocation", "clientcountry", "clientregion", "clientcity", "clienttimezone":
		return true
	}
	for _, prefix := range []string{"xforwarded", "xgeo", "geoip", "xvercelip", "cloudfrontviewer", "xappenginecity", "xappenginecountry", "xappengineregion"} {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

func PrepareCodexAlphaSearchBody(body []byte) ([]byte, error) {
	if !json.Valid(body) {
		return nil, fmt.Errorf("Codex Alpha Search request must be a JSON object")
	}
	root := ojson.ParseBytes(body)
	path := codexJSONPath{label: "search"}
	if err := validateCodexObject(root, "Codex Alpha Search request"); err != nil {
		return nil, err
	}
	for _, field := range []string{"id", "model", "query"} {
		if value := root.Get(field); value.Type != ojson.Null && value.Type != ojson.String {
			return nil, fmt.Errorf("%s must be a string", field)
		}
	}
	doc := ojson.NewDoc(body)
	if err := cleanSearchLocation(doc, root, path, false); err != nil {
		return nil, err
	}
	_ = doc.Delete("prompt_cache_key")
	_ = doc.Delete("prompt_cache_retention")
	for _, field := range []string{"commands", "metadata", "client_metadata"} {
		value := root.Get(field)
		if value.Type == ojson.Null {
			continue
		}
		if !value.IsObject() {
			return nil, fmt.Errorf("%s must be an object", field)
		}
		if err := stripCodexStructuredLocation(doc, value, (codexJSONPath{}).field(field), field != "commands"); err != nil {
			return nil, err
		}
	}
	return doc.Bytes(), nil
}

func stripCodexStructuredLocation(doc *ojson.Doc, value ojson.Result, path codexJSONPath, metadata bool) error {
	if value.IsArray() {
		for i, item := range value.Array() {
			if err := stripCodexStructuredLocation(doc, item, path.index(i), metadata); err != nil {
				return err
			}
		}
		return nil
	}
	if !value.IsObject() {
		return nil
	}
	if err := validateCodexObject(value, path.label); err != nil {
		return err
	}
	if !metadata {
		if err := cleanSearchLocation(doc, value, path, false); err != nil {
			return err
		}
	}
	var err error
	value.ForEach(func(key, child ojson.Result) bool {
		childPath := path.field(key.Str)
		normalized := normalizeCodexOriginKey(key.Str)
		switch {
		case !metadata && (key.Str == "user_location" || key.Str == "request_country"):
		case metadata && codexLocationMetadataKey(normalized):
			err = doc.Delete(childPath.key)
		case metadata && normalized == "xcodexturnmetadata" && child.Type == ojson.String:
			if clean, ok := cleanCodexTurnMetadata(child.Str); ok {
				err = doc.Set(childPath.key, clean)
			} else {
				err = doc.Delete(childPath.key)
			}
		default:
			err = stripCodexStructuredLocation(doc, child, childPath, metadata)
		}
		return err == nil
	})
	return err
}

func codexLocationMetadataKey(key string) bool {
	switch key {
	case "location", "geolocation", "country", "countrycode", "region", "regioncode",
		"city", "timezone", "latitude", "longitude", "ip", "ipaddress":
		return true
	default:
		return codexOriginKey(key)
	}
}
