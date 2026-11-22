package config

import (
	"strings"
	"testing"
)

func TestSharesValidation(t *testing.T) {
	ok := Default()
	ok.ShareUsers = []ShareUser{{Name: "alice"}, {Name: "tv"}}
	ok.Shares = []Share{{Name: "photos", Access: AccessPrivate, Users: []string{"alice"}, ReadUsers: []string{"tv"}},
		{Name: "media", Access: AccessPublicRead}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(c *Config){
		"bad share name":  func(c *Config) { c.Shares[0].Name = "../etc" },
		"reserved share":  func(c *Config) { c.Shares[0].Name = "homes" },
		"case duplicate":  func(c *Config) { c.Shares[1].Name = "Photos" },
		"bad access":      func(c *Config) { c.Shares[0].Access = "everyone" },
		"unknown user":    func(c *Config) { c.Shares[0].Users = []string{"bob"} },
		"both lists":      func(c *Config) { c.Shares[0].ReadUsers = []string{"alice"} },
		"reserved user":   func(c *Config) { c.ShareUsers[0].Name = "root" },
		"bad user name":   func(c *Config) { c.ShareUsers[0].Name = "Alice Smith" },
		"comment newline": func(c *Config) { c.Shares[0].Comment = "a\n[global]" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := ok
			c.Shares = append([]Share(nil), ok.Shares...)
			c.ShareUsers = append([]ShareUser(nil), ok.ShareUsers...)
			mutate(&c)
			if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "share") {
				t.Errorf("want a share error, got %v", err)
			}
		})
	}
}
