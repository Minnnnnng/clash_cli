package mihomo

// VersionResponse represents the response from GET /version.
type VersionResponse struct {
	Version string `json:"version"`
	Meta    bool   `json:"meta"`
	Premium bool   `json:"premium"`
}

// ConfigsResponse represents the response from GET /configs.
type ConfigsResponse struct {
	Port      int       `json:"port"`
	SocksPort int       `json:"socks-port"`
	MixedPort int       `json:"mixed-port"`
	Mode      string    `json:"mode"`
	LogLevel  string    `json:"log-level"`
	Tun       TunConfig `json:"tun"`
}

// TunConfig represents the TUN section of mihomo runtime configuration.
type TunConfig struct {
	Enable bool   `json:"enable"`
	Stack  string `json:"stack"`
}

// ProxiesResponse represents the response from GET /proxies.
type ProxiesResponse struct {
	Proxies map[string]ProxyInfo `json:"proxies"`
}

// ProxyInfo describes a single proxy node or proxy group.
type ProxyInfo struct {
	Name    string         `json:"name"`
	Type    string         `json:"type"`
	Now     string         `json:"now"`
	All     []string       `json:"all"`
	History []DelayHistory `json:"history"`
}

// DelayHistory stores a single recorded latency check result.
type DelayHistory struct {
	Time  string `json:"time"`
	Delay int    `json:"delay"`
}

// ConnectionsResponse represents the response from GET /connections.
type ConnectionsResponse struct {
	DownloadTotal int64        `json:"downloadTotal"`
	UploadTotal   int64        `json:"uploadTotal"`
	Connections   []Connection `json:"connections"`
}

// Connection describes an active network connection tracked by mihomo.
type Connection struct {
	ID          string             `json:"id"`
	Metadata    ConnectionMetadata `json:"metadata"`
	Upload      int64              `json:"upload"`
	Download    int64              `json:"download"`
	Start       string             `json:"start"`
	Chains      []string           `json:"chains"`
	Rule        string             `json:"rule"`
	RulePayload string             `json:"rulePayload"`
}

// ConnectionMetadata contains network address and protocol details for a connection.
type ConnectionMetadata struct {
	Network         string `json:"network"`
	Type            string `json:"type"`
	SourceIP        string `json:"sourceIP"`
	DestinationIP   string `json:"destinationIP"`
	SourcePort      string `json:"sourcePort"`
	DestinationPort string `json:"destinationPort"`
	Host            string `json:"host"`
}

// LogEvent represents a single streaming log line from GET /logs.
type LogEvent struct {
	Type    string `json:"type"`
	Payload string `json:"payload"`
}

// TrafficEvent represents a single bandwidth sample from GET /traffic.
type TrafficEvent struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

// ProviderInfo describes a proxy provider from GET /providers/proxies.
type ProviderInfo struct {
	Name        string      `json:"name"`
	Type        string      `json:"type"`
	VehicleType string      `json:"vehicleType"`
	Proxies     []ProxyInfo `json:"proxies"`
	UpdatedAt   string      `json:"updatedAt"`
}

// RuleProviderInfo describes a rule provider from GET /providers/rules.
type RuleProviderInfo struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	VehicleType string `json:"vehicleType"`
	Behavior    string `json:"behavior"`
	Format      string `json:"format"`
	UpdatedAt   string `json:"updatedAt"`
	RuleCount   int    `json:"ruleCount"`
}

// RulesResponse represents the response from GET /rules.
type RulesResponse struct {
	Rules []RuleInfo `json:"rules"`
}

// RuleInfo describes a single active routing rule from mihomo.
type RuleInfo struct {
	Type    string `json:"type"`
	Payload string `json:"payload"`
	Proxy   string `json:"proxy"`
	Size    int    `json:"size,omitempty"`
}

// DNSQueryResponse represents the response from GET /dns/query.
type DNSQueryResponse struct {
	Status int         `json:"Status"`
	Answer []DNSAnswer `json:"Answer"`
}

// DNSAnswer represents a single DNS record returned by GET /dns/query.
type DNSAnswer struct {
	Name string `json:"name"`
	Type int    `json:"type"`
	TTL  int    `json:"TTL"`
	Data string `json:"data"`
}
