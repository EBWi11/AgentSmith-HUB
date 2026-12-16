package local_plugin

import (
	"AgentSmith-HUB/local_plugin/cidr_match"
	"AgentSmith-HUB/local_plugin/is_private_ip"
	"AgentSmith-HUB/local_plugin/parse_json_data"
	"context"

	// time plugins
	tday "AgentSmith-HUB/local_plugin/time/dayofweek"
	thour "AgentSmith-HUB/local_plugin/time/hourofday"
	tnow "AgentSmith-HUB/local_plugin/time/now"
	tparse "AgentSmith-HUB/local_plugin/time/parse_timestamp"
	tdate "AgentSmith-HUB/local_plugin/time/timestamp_to_date"

	// encoding / hash
	b64codec "AgentSmith-HUB/local_plugin/encoding/base64_codec"
	b64dec "AgentSmith-HUB/local_plugin/encoding/base64_decode"
	b64enc "AgentSmith-HUB/local_plugin/encoding/base64_encode"
	hmd5 "AgentSmith-HUB/local_plugin/encoding/hash_md5"
	hsha1 "AgentSmith-HUB/local_plugin/encoding/hash_sha1"
	hsha256 "AgentSmith-HUB/local_plugin/encoding/hash_sha256"

	// url
	edomain "AgentSmith-HUB/local_plugin/url/extract_domain"
	esub "AgentSmith-HUB/local_plugin/url/extract_subdomain"
	etld "AgentSmith-HUB/local_plugin/url/extract_tld"
	parseuri "AgentSmith-HUB/local_plugin/url/parse_uri"

	// geo
	"AgentSmith-HUB/local_plugin/geo_match"

	// user agent
	pua "AgentSmith-HUB/local_plugin/user_agent/parse_user_agent"

	// string manipulation
	sreplace "AgentSmith-HUB/local_plugin/string/replace"

	// regex
	rextract "AgentSmith-HUB/local_plugin/regex/extract"
	rreplace "AgentSmith-HUB/local_plugin/regex/replace"

	// alert suppression
	suppressonce "AgentSmith-HUB/local_plugin/suppress_once"

	// threat intelligence
	shodan "AgentSmith-HUB/local_plugin/shodan"
	suppress "AgentSmith-HUB/local_plugin/suppress"
	threatbook "AgentSmith-HUB/local_plugin/threatbook"
	virustotal "AgentSmith-HUB/local_plugin/virustotal"

	addrule "AgentSmith-HUB/local_plugin/add_rule"
	getconfig "AgentSmith-HUB/local_plugin/get_config"
	llmcall "AgentSmith-HUB/local_plugin/llm_call"

	"AgentSmith-HUB/common"
	"strings"
)

// for checknode
var LocalPluginBoolRes = map[string]func(...interface{}) (bool, error){
	"isPrivateIP":          is_private_ip.Eval,
	"cidrMatch":            cidr_match.Eval,
	"geoMatch":             geo_match.Eval,
	"base64OffsetContains": b64codec.OffsetContains,
	"suppressOnce":         suppressonce.Eval,
	"suppress":             suppress.Eval,
}

// for append or other usage
var LocalPluginInterfaceAndBoolRes = map[string]func(...interface{}) (interface{}, bool, error){
	"addRule":   addrule.Eval,
	"getConfig": getconfig.Eval,
	"parseJSON": parse_json_data.Eval,

	// time helpers
	"now":            tnow.Eval,
	"dayOfWeek":      tday.Eval,
	"hourOfDay":      thour.Eval,
	"tsToDate":       tdate.Eval,
	"parseTimestamp": tparse.Eval,

	// encoding / hash
	"base64Encode": b64enc.Eval,
	"base64Decode": b64dec.Eval,
	"hashMD5":      hmd5.Eval,
	"hashSHA1":     hsha1.Eval,
	"hashSHA256":   hsha256.Eval,

	// url parsing
	"extractDomain":    edomain.Eval,
	"extractTLD":       etld.Eval,
	"extractSubdomain": esub.Eval,
	"parseURI":         parseuri.Eval,

	// user agent
	"parseUA": pua.Eval,

	// string manipulation
	"replace": sreplace.Eval,

	// regex
	"regexExtract": rextract.Eval,
	"regexReplace": rreplace.Eval,

	// threat intelligence
	"virusTotal": virustotal.Eval,
	"shodan":     shodan.Eval,
	"threatBook": threatbook.Eval,
}

// HTTP plugins accept the Agent deadline while keeping their original Eval signature.
var ContextEvaluators = map[string]func(context.Context, ...interface{}) (interface{}, bool, error){
	"addRule":    addrule.EvalContext,
	"virusTotal": virustotal.EvalContext,
	"threatBook": threatbook.EvalContext,
	"shodan":     shodan.EvalContext,
	"llmCall":    llmcall.EvalContext,
}

// RegisterLLMCallIfConfigured registers the llmCall plugin when config has llm_api_key set.
// Called from plugin package after loadHubConfig. Not registered in init so that config is available.
func RegisterLLMCallIfConfigured() bool {
	if common.Config == nil || strings.TrimSpace(common.Config.LLMApiKey) == "" {
		return false
	}
	LocalPluginInterfaceAndBoolRes["llmCall"] = llmcall.Eval
	LocalPluginDesc["llmCall"] = "Append: single-shot LLM call. System prompt as first argument; optional userMessage, model, maxTokens. API key and base URL from config (llm_api_key, llm_base_url). Args: systemPrompt string (required), userMessage string (optional), model string (optional), maxTokens int (optional)."
	return true
}

var LocalPluginDesc = map[string]string{
	// hub API tools (for agent)
	"addRule": "Tool: add a single rule to a ruleset. " +
		"Args: rulesetId string, ruleContent string (one <rule>...</rule> XML), autoApply bool (optional, default true). " +
		"With autoApply=true, applied means saved on the leader. Runtime activation may still be pending. " +
		"When autoApply=false the rule is staged as a pending change for human review. " +
		"Tests return preview only. Never report a preview or pending change as live. Do not retry conflicts or unknown outcomes.",
	"getConfig": "Tool: read component configuration from in-process memory (fast, no HTTP). " +
		"Args: componentType string (\"ruleset\"|\"input\"|\"output\"|\"project\"), id string (optional). " +
		"With id: returns the raw config string for that component. " +
		"Without id: returns JSON {count, items: {id: config}} listing all components of that type. " +
		"Use this to inspect existing rulesets before writing a new rule, or to understand the pipeline topology.",

	// check node
	"isPrivateIP":          "Check node: true if IP is private RFC1918/loopback/link-local. Args: ip string.",
	"cidrMatch":            "Check node: true if IP within CIDR. Args: ip string, cidr string.",
	"geoMatch":             "Check node: true if IP country ISO matches expected. Args: ip, countryISO.",
	"base64OffsetContains": "Check node: search text for a plaintext needle encoded at any of the three Base64 byte offsets. Case-sensitive. Args: text, needle, optional format (std, rawstd, url, rawurl), optional charset (utf8, utf16le, utf16be, utf16, wide).",
	"suppressOnce":         "Check node: alert suppression. Args: key(any), windowSec, ruleid(optional). Returns true only first time within window. Use ruleid to isolate different rules.",

	// time append
	"now":            "Append: current time. Args: optional format (unix|ms|rfc3339).",
	"dayOfWeek":      "Append: day of week 0-6 (Sun=0). Args: optional timestamp.",
	"hourOfDay":      "Append: hour of day 0-23. Args: optional timestamp.",
	"tsToDate":       "Append: convert Unix timestamp to RFC3339 string. Args: timestamp int64.",
	"parseTimestamp": "Append: parse text into Unix seconds using a Go time layout. Defaults to UTC without a timezone in the layout. Args: text, layout, optional offsetSeconds.",

	// encoding / hash append
	"base64Encode": "Append: Base64-encode input. Args: input, optional format (std, rawstd, url, rawurl), optional charset (utf8, utf16le, utf16be, utf16, wide).",
	"base64Decode": "Append: decode a complete Base64 value. Args: input, optional format (std, rawstd, url, rawurl), optional charset (utf8, utf16le, utf16be, utf16, wide).",
	"hashMD5":      "Append: MD5 hex of string. Args: string.",
	"hashSHA1":     "Append: SHA1 hex of string. Args: string.",
	"hashSHA256":   "Append: SHA256 hex of string. Args: string.",

	// url append
	"extractDomain":    "Append: extract domain from URL/host. Args: urlOrHost string.",
	"extractTLD":       "Append: extract TLD from domain. Args: domain string.",
	"extractSubdomain": "Append: extract subdomain from host. Args: host string.",
	"parseURI":         "Append: parse URI string into JSON object with path, query parameters, and other components. Args: uri string.",

	// ua
	"parseUA": "Append: parse user agent to map. Args: ua string.",

	// misc
	"parseJSON": "Append: parse JSON string into map. Args: json string.",

	// string manipulation
	"replace": "Append: replace all occurrences of substring. Args: input, old, new.",

	// regex
	"regexExtract": "Append: extract text using regex. Returns match or capture groups. Args: input, pattern.",
	"regexReplace": "Append: replace text using regex. Supports $1, $2 references. Args: input, pattern, replacement.",

	// threat intelligence
	"virusTotal": "Append: query VirusTotal for file hash reputation. Returns detection info with caching. Args: hash string (MD5/SHA1/SHA256), apiKey string (optional - fallback to VIRUSTOTAL_API_KEY env var).",
	"shodan":     "Append: query Shodan for IP address infrastructure info. Returns host details with caching. Args: ip string (IPv4/IPv6), apiKey string (optional - fallback to SHODAN_API_KEY env var).",
	"threatBook": "Append: query ThreatBook (微步在线) for threat intelligence. Returns comprehensive threat info with caching. Args: queryValue string, queryType string (ip/domain/file/url), apiKey string (optional - fallback to THREATBOOK_API_KEY env var).",
}
