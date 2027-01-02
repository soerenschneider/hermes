package config

import (
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Db              *DbConf `yaml:"db"`
	DeadLetterQueue string  `yaml:"dead_letter_queue,omitempty"`
	// DedupWindow drops notifications identical to one accepted within the window, 0 disables it.
	DedupWindow time.Duration `yaml:"dedup_window" validate:"gte=0"`

	Gotify   []GotifyConf   `yaml:"gotify" validate:"dive"`
	Awtrix   []AwtrixConf   `yaml:"awtrix" validate:"dive"`
	Telegram []TelegramConf `yaml:"telegram" validate:"dive"`
	Email    []EmailConf    `yaml:"email" validate:"dive"`
	Webhook  []WebhookConf  `yaml:"webhook" validate:"dive"`

	EventSourceImpl []string   `yaml:"events_impl" validate:"required,dive,oneof=kafka rabbitmq http smtp"`
	Kafka           *KafkaConf `yaml:"kafka"`
	RabbitMq        *RabbitMq  `yaml:"rabbitmq"`
	Http            *HttpConf  `yaml:"http"`
	Smtp            *SmtpConf  `yaml:"smtp"`

	MetricsAddr string `yaml:"metrics_addr" validate:"omitempty,tcp_addr"`
}

type DbConf struct {
	Type string `yaml:"type" validate:"oneof=memory sqlite"`

	Name string `yaml:"name"`
}

type GotifyConf struct {
	ServiceUri string `yaml:"uri" validate:"required"`
	GotifyAddr string `yaml:"addr" validate:"required,url"`
	Token      string `yaml:"token" validate:"required_without=TokenFile"`
	TokenFile  string `yaml:"token_file" validate:"required_without=Token,omitempty,file"`
}

type AwtrixConf struct {
	ServiceUri string `yaml:"uri" validate:"required"`
	Addr       string `yaml:"addr" validate:"required,url"`
}

type TelegramConf struct {
	ServiceUri string  `yaml:"uri" validate:"required"`
	Token      string  `yaml:"token" validate:"required_without=TokenFile"`
	TokenFile  string  `yaml:"token_file" validate:"required_without=Token,omitempty,file"`
	Receivers  []int64 `yaml:"receivers" validate:"required"`
}

type EmailConf struct {
	ServiceUri string   `yaml:"uri" validate:"required"`
	Sender     string   `yaml:"sender" validate:"required"`
	Receivers  []string `yaml:"receivers" validate:"required"`
	Host       string   `yaml:"host" validate:"required"`

	UserName     string `yaml:"user_name" validate:"required_without=UserNameFile"`
	UserNameFile string `yaml:"user_name_file" validate:"required_without=UserName,omitempty,file"`

	Password     string `yaml:"password" validate:"required_without=PasswordFile"`
	PasswordFile string `yaml:"password_file" validate:"required_without=Password,omitempty,file"`
}

// WebhookConf sends notifications to any HTTP endpoint. The body is a text/template with
// .Subject and .Message; the json function renders a value as a JSON literal.
type WebhookConf struct {
	ServiceUri      string            `yaml:"uri" validate:"required"`
	Url             string            `yaml:"url" validate:"required,http_url"`
	Method          string            `yaml:"method" validate:"omitempty,oneof=POST PUT PATCH"`
	Headers         map[string]string `yaml:"headers"`
	BodyTemplate    string            `yaml:"body_template"`
	BearerToken     string            `yaml:"bearer_token" validate:"excluded_with=BearerTokenFile"`
	BearerTokenFile string            `yaml:"bearer_token_file" validate:"excluded_with=BearerToken,omitempty,file"`
}

type KafkaConf struct {
	// Mandatory options
	Enabled bool     `yaml:"enabled"`
	Brokers []string `yaml:"brokers" validate:"dive,required"`
	Topic   string   `yaml:"topic" validate:"required"`
	GroupId string   `yaml:"group_id" validate:"required"`

	// Advanced options
	Partition   int    `yaml:"partition" validate:"gte=0"`
	TlsCertFile string `yaml:"tls_cert_file" validate:"omitempty,file"`
	TlsKeyFile  string `yaml:"tls_key_file" validate:"omitempty,file"`
}

type RabbitMq struct {
	// Mandatory options
	Broker       string `yaml:"broker" validate:"required"`
	Port         int    `yaml:"port" validate:"omitempty,gte=80,lt=65535"`
	QueueName    string `yaml:"queue" validate:"required"`
	ConsumerName string `yaml:"consumer"`
	Vhost        string `yaml:"vhost" validate:"required,startswith=/"`
	Username     string `yaml:"username" validate:"required"`
	Password     string `yaml:"password" validate:"required"`
	UseSsl       bool   `yaml:"use_ssl"`

	// Advanced options
	TlsCertFile string `yaml:"tls_cert_file" validate:"omitempty,file"`
	TlsKeyFile  string `yaml:"tls_key_file" validate:"omitempty,file"`
}

type HttpConf struct {
	// Mandatory options
	Enabled bool   `yaml:"enabled"`
	Address string `yaml:"address" validate:"required"`

	// Advanced options
	TlsCertFile string `yaml:"tls_cert_file" validate:"required_with=TlsKeyFile TlsClientCa,omitempty,filepath"`
	TlsKeyFile  string `yaml:"tls_key_file" validate:"required_with=TlsCertFile TlsClientCa,omitempty,filepath"`
	TlsClientCa string `yaml:"tls_client_ca_file" validate:"omitempty,filepath"`
}

// SmtpConf configures the smtp event source. Clients authenticate using x509 client
// certificates, therefore TLS is mandatory.
type SmtpConf struct {
	Address string `yaml:"address" validate:"required,hostname_port"`
	Domain  string `yaml:"domain" validate:"required"`

	TlsCertFile string `yaml:"tls_cert_file" validate:"required,file"`
	TlsKeyFile  string `yaml:"tls_key_file" validate:"required,file"`
	TlsClientCa string `yaml:"tls_client_ca_file" validate:"required,file"`

	// ImplicitTls expects TLS right away (usually port 465) instead of offering STARTTLS.
	ImplicitTls bool `yaml:"implicit_tls"`
	// AllowedClients are patterns (path.Match syntax, e.g. "*.prod.lan") matched against the
	// client certificate's common name and DNS SANs. Empty allows every verified certificate.
	AllowedClients []string `yaml:"allowed_clients"`
}

func getDefaultConfig() *Config {
	return &Config{
		Http: &HttpConf{
			Enabled: true,
			Address: "0.0.0.0:8080",
		},
		MetricsAddr: "0.0.0.0:9223",
		DedupWindow: 5 * time.Minute,
	}
}

func Read(file string) (*Config, error) {
	content, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}

	conf := getDefaultConfig()
	err = yaml.Unmarshal(content, conf)
	return conf, err
}
