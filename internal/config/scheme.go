package config

import (
	"github.com/pikvm/pikvmgo/internal/validators"
)

func fp(v float64) *float64 { return &v }

// MakeScheme returns the default configuration schema, ported from
// kvmd/apps/_scheme.py. The OCR section is intentionally omitted (ADR-006).
func MakeScheme() Scheme {
	accessLogFormat := "[%P / %{X-Real-IP}i] '%r' => %s; size=%b ---" +
		" referer='%{Referer}i'; user_agent='%{User-Agent}i'"

	return Scheme{
		"clients": Scheme{
			"kvmd":     Scheme{"timeout": O(5.0, validators.FloatF01)},
			"nbd":      Scheme{"timeout": O(5.0, validators.FloatF01)},
			"pst":      Scheme{"timeout": O(5.0, validators.FloatF01)},
			"streamer": Scheme{"http": Scheme{"timeout": O(5.0, validators.FloatF01)}},
		},

		"kvmd": Scheme{
			"server": Scheme{
				"unix":              O("/run/kvmd/kvmd.sock", validators.AbsPath).U("unix_path"),
				"unix_rm":           O(true, validators.Bool),
				"unix_mode":         O(0o660, validators.UnixMode).H(HintOct),
				"heartbeat":         O(15.0, validators.FloatF01),
				"access_log_format": O(accessLogFormat, validators.StrippedString),
			},

			"auth": Scheme{
				"enabled":         O(true, validators.Bool),
				"expire":          O(0, validators.Expire),
				"extend":          O(false, validators.Bool),
				"allow_redirects": O([]string{"/", "/kvm", "/kvm/"}, validators.StringList),
				"usc": Scheme{
					"users":       O([]string{}, validators.UsersList),
					"groups":      O([]string{}, validators.UsersList),
					"kvmd_users":  O([]string{"root"}, validators.UsersList),
					"kvmd_groups": O([]string{"kvmd-selfauth"}, validators.UsersList),
				},
				"internal": Scheme{
					"type":        O("htpasswd", validators.StrippedString),
					"force_users": O([]string{}, validators.UsersList),
				},
				"external": Scheme{
					"type": O("", validators.StrippedString),
				},
				"totp": Scheme{
					"secret": Scheme{
						"file": O("/etc/kvmd/totp.secret", validators.AbsPath).E(""),
					},
				},
			},

			"info": Scheme{
				"meta":   O("/etc/kvmd/meta.yaml", validators.AbsPath),
				"extras": O("/usr/share/kvmd/extras", validators.AbsPath),
				"hw": Scheme{
					"platform":     O("/usr/lib/kvmd/platform", validators.AbsPath).U("platform_path"),
					"vcgencmd_cmd": O([]string{"/usr/bin/vcgencmd"}, validators.Command),
					"ignore_past":  O(false, validators.Bool),
					"state_poll":   O(5.0, validators.FloatF01),
				},
				"fan": Scheme{
					"daemon":     O("kvmd-fan", validators.StrippedString),
					"unix":       O("", validators.AbsPath).E("").U("unix_path"),
					"timeout":    O(5.0, validators.FloatF01),
					"state_poll": O(5.0, validators.FloatF01),
				},
			},

			"log_reader": Scheme{
				"enabled": O(true, validators.Bool),
				"s6_dir":  O("", validators.AbsPath).E(""),
			},
			"prometheus": Scheme{"auth": Scheme{"enabled": O(true, validators.Bool)}},

			"hid": Scheme{
				"type":   O("", validators.StrippedStringNotEmpty),
				"keymap": O("/usr/share/kvmd/keymaps/en-us", validators.AbsPath),
			},

			"atx": Scheme{"type": O("", validators.StrippedStringNotEmpty)},
			"msd": Scheme{"type": O("", validators.StrippedStringNotEmpty)},

			"streamer": Scheme{
				"forever":        O(false, validators.Bool),
				"reset_delay":    O(1.0, validators.FloatF0),
				"shutdown_delay": O(10.0, validators.FloatF01),
				"state_poll":     O(1.0, validators.FloatF01),
				"quality":        O(80, validators.StreamQuality).E(0),
				"resolution": Scheme{
					"default":   O("", validators.StreamResolution).E("").U("resolution"),
					"available": O([]string{}, validators.StringListWith(validators.StreamResolution)).U("available_resolutions"),
				},
				"desired_fps": Scheme{
					"default": O(30, validators.StreamFPS).U("desired_fps"),
					"min":     O(0, validators.StreamFPS).U("desired_fps_min"),
					"max":     O(90, validators.StreamFPS).U("desired_fps_max"),
				},
				"h264_bitrate": Scheme{
					"default": O(0, validators.StreamH264Bitrate).E(0).U("h264_bitrate"),
					"min":     O(25, validators.StreamH264Bitrate).U("h264_bitrate_min"),
					"max":     O(20000, validators.StreamH264Bitrate).U("h264_bitrate_max"),
				},
				"h264_gop": Scheme{
					"default": O(0, validators.StreamH264GOP).U("h264_gop"),
					"min":     O(0, validators.StreamH264GOP).U("h264_gop_min"),
					"max":     O(60, validators.StreamH264GOP).U("h264_gop_max"),
				},
				"h264_boost":           O(false, validators.Bool),
				"slowdown":             O(false, validators.Bool),
				"passthrough":          O(false, validators.Bool),
				"unix":                 O("/run/kvmd/ustreamer.sock", validators.AbsPath).U("unix_path"),
				"timeout":              O(2.0, validators.FloatF01),
				"snapshot_timeout":     O(5.0, validators.FloatF01),
				"process_name_prefix":  O("kvmd/streamer", validators.StrippedString),
				"pre_start_cmd":        O([]string{"/bin/true", "pre-start"}, validators.Command),
				"pre_start_cmd_remove": O([]string{}, validators.Options),
				"pre_start_cmd_append": O([]string{}, validators.Options),
				"cmd":                  O([]string{"/bin/true"}, validators.Command),
				"h264_cmd":             O([]string{}, validators.Command).E([]string{}),
				"cmd_remove":           O([]string{}, validators.Options),
				"cmd_append":           O([]string{}, validators.Options),
				"post_stop_cmd":        O([]string{"/bin/true", "post-stop"}, validators.Command),
				"post_stop_cmd_remove": O([]string{}, validators.Options),
				"post_stop_cmd_append": O([]string{}, validators.Options),
			},

			"snapshot": Scheme{
				"idle_interval": O(0.0, validators.FloatF0),
				"live_interval": O(0.0, validators.FloatF0),
				"wakeup_key":    O("", validators.HIDKey).E(""),
				"wakeup_move":   O(0, validators.HIDMouseMove),
				"online_delay":  O(5.0, validators.FloatF0),
				"retries":       O(10, validators.IntF1),
				"retries_delay": O(3.0, validators.FloatF01),
			},

			"gpio": Scheme{
				"state_poll": O(0.1, validators.FloatF01),
				"drivers":    Scheme{},
				"scheme":     Scheme{},
				"view": Scheme{
					"header": Scheme{"title": O("GPIO", validators.UGPIOViewTitle)},
					"table":  O([]any{}, validators.UGPIOViewTable).H(HintInlinedItems),
				},
			},

			"switch": Scheme{
				"device":            O("/dev/kvmd-switch", validators.AbsPath),
				"default_edid":      O("/etc/kvmd/switch-edid.hex", validators.AbsPath),
				"ignore_hpd_on_top": O(false, validators.Bool),
			},
		},

		"media": Scheme{
			"server": Scheme{
				"unix":              O("/run/kvmd/media.sock", validators.AbsPath).U("unix_path"),
				"unix_rm":           O(true, validators.Bool),
				"unix_mode":         O(0o660, validators.UnixMode).H(HintOct),
				"heartbeat":         O(15.0, validators.FloatF01),
				"access_log_format": O(accessLogFormat, validators.StrippedString),
			},
			"memsink": Scheme{
				"jpeg": Scheme{
					"sink":             O("", validators.StrippedString).U("obj"),
					"lock_timeout":     O(1.0, validators.FloatF01),
					"wait_timeout":     O(1.0, validators.FloatF01),
					"drop_same_frames": O(0.0, validators.FloatF0),
				},
				"h264": Scheme{
					"sink":             O("", validators.StrippedString).U("obj"),
					"lock_timeout":     O(1.0, validators.FloatF01),
					"wait_timeout":     O(1.0, validators.FloatF01),
					"drop_same_frames": O(0.0, validators.FloatF0),
				},
			},
		},

		"pst": Scheme{
			"server": Scheme{
				"unix":              O("/run/kvmd/pst.sock", validators.AbsPath).U("unix_path"),
				"unix_rm":           O(true, validators.Bool),
				"unix_mode":         O(0o660, validators.UnixMode).H(HintOct),
				"heartbeat":         O(15.0, validators.FloatF01),
				"access_log_format": O(accessLogFormat, validators.StrippedString),
			},
			"ro_retries_delay": O(10.0, validators.FloatF01),
			"ro_cleanup_delay": O(3.0, validators.FloatF01),
			"remount_cmd": O([]string{
				"/usr/bin/sudo", "--non-interactive",
				"/usr/bin/kvmd-helper-pst-remount", "{mode}",
			}, validators.Command),
		},

		"otg": Scheme{
			"vendor_id":      O(0x1D6B, validators.OTGID).H(HintHex),
			"product_id":     O(0x0104, validators.OTGID).H(HintHex),
			"manufacturer":   O("PiKVM", validators.StrippedString),
			"product":        O("PiKVM Composite Device", validators.StrippedString),
			"serial":         O("CAFEBABE", validators.StrippedString).N(nil),
			"config":         O(nil, validators.StrippedString).N(nil),
			"device_version": O(-1, validators.NumberInt(fp(-1), fp(0xFFFF))).H(HintHex),
			"usb_version":    O(0x0200, validators.OTGID).H(HintHex),
			"max_power":      O(250, validators.NumberInt(fp(50), fp(500))),
			"remote_wakeup":  O(true, validators.Bool),
			"udc":            O("", validators.PrintableFilename).E(""),
			"endpoints":      O(9, validators.IntF0),
			"init_delay":     O(3.0, validators.FloatF01),
			"user":           O("kvmd", validators.User),
			"meta":           O("/run/kvmd/otg", validators.AbsPath),
			"devices": Scheme{
				"hid": Scheme{
					"keyboard":  Scheme{"start": O(true, validators.Bool)},
					"mouse":     Scheme{"start": O(true, validators.Bool)},
					"mouse_alt": Scheme{"start": O(true, validators.Bool)},
				},
				"msd": Scheme{
					"start": O(true, validators.Bool),
					"default": Scheme{
						"file":      O("", validators.AbsPath).E("").U("image_path"),
						"stall":     O(false, validators.Bool),
						"cdrom":     O(true, validators.Bool),
						"rw":        O(false, validators.Bool),
						"removable": O(true, validators.Bool),
						"fua":       O(true, validators.Bool),
						"inquiry_string": Scheme{
							"cdrom": inquiryString("Optical Drive"),
							"flash": inquiryString("Flash Drive"),
						},
					},
				},
				"serial": Scheme{
					"enabled": O(false, validators.Bool),
					"start":   O(true, validators.Bool),
					"driver":  O("acm", validators.OTGSerial),
				},
				"ethernet": Scheme{
					"enabled":  O(false, validators.Bool),
					"start":    O(true, validators.Bool),
					"driver":   O("ecm", validators.OTGEthernet),
					"host_mac": O("", validators.MAC).E(""),
					"kvm_mac":  O("", validators.MAC).E(""),
				},
				"audio": Scheme{
					"enabled":  O(false, validators.Bool),
					"start":    O(true, validators.Bool),
					"speakers": Scheme{"enabled": O(false, validators.Bool)},
					"mic":      Scheme{"enabled": O(true, validators.Bool)},
				},
				"camera": Scheme{
					"enabled": O(false, validators.Bool),
					"start":   O(true, validators.Bool),
					"safe":    O(false, validators.Bool),
					"resolution": Scheme{
						"max":     O("1280x720", validators.StreamResolution),
						"default": O("", validators.StreamResolution).E(""),
					},
					"streaming": Scheme{
						"max_packet": O(1024, validators.NumberInt(fp(1), fp(1024))),
						"interval":   O(4, validators.NumberInt(fp(1), fp(16))),
					},
					"controls": Scheme{
						"ct_mask": O(0x00000E, validators.NumberInt(fp(0), fp(0xFFFFFF))),
						"pu_mask": O(0x175B, validators.NumberInt(fp(0), fp(0xFFFF))),
					},
				},
				"drives": Scheme{
					"enabled": O(false, validators.Bool),
					"start":   O(true, validators.Bool),
					"count":   O(1, validators.IntF1),
					"default": Scheme{
						"stall":     O(false, validators.Bool),
						"cdrom":     O(false, validators.Bool),
						"rw":        O(true, validators.Bool),
						"removable": O(true, validators.Bool),
						"fua":       O(true, validators.Bool),
						"inquiry_string": Scheme{
							"cdrom": inquiryString("Optical Drive"),
							"flash": inquiryString("Flash Drive"),
						},
					},
				},
			},
		},

		"otgnet": Scheme{
			"iface": Scheme{
				"net": O("172.30.30.0/24", validators.Net(true, false)),
			},
			"firewall": Scheme{
				"allow_icmp":    O(true, validators.Bool),
				"allow_tcp":     O([]any{}, validators.PortsList),
				"allow_udp":     O([]any{67}, validators.PortsList),
				"forward_iface": O("", validators.StrippedString),
			},
			"commands": Scheme{
				"ip_cmd":               O([]string{"/usr/bin/ip"}, validators.Command),
				"iptables_cmd":         O([]string{"/usr/sbin/iptables", "--wait=5"}, validators.Command),
				"sysctl_cmd":           O([]string{"/usr/sbin/sysctl"}, validators.Command),
				"pre_start_cmd":        O([]string{"/bin/true", "pre-start"}, validators.Command),
				"pre_start_cmd_remove": O([]string{}, validators.Options),
				"pre_start_cmd_append": O([]string{}, validators.Options),
				"post_start_cmd": O([]string{
					"/usr/bin/systemd-run",
					"--unit=kvmd-otgnet-dnsmasq",
					"/usr/sbin/dnsmasq",
					"--conf-file=/dev/null",
					"--pid-file",
					"--user=dnsmasq",
					"--interface={iface}",
					"--port=0",
					"--dhcp-range={dhcp_ip_begin},{dhcp_ip_end},24h",
					"--dhcp-leasefile=/run/kvmd/dnsmasq.lease",
					"--dhcp-option={dhcp_option_3}",
					"--dhcp-option=6",
					"--keep-in-foreground",
				}, validators.Command),
				"post_start_cmd_remove": O([]string{}, validators.Options),
				"post_start_cmd_append": O([]string{}, validators.Options),
				"pre_stop_cmd": O([]string{
					"/usr/bin/systemctl", "stop", "kvmd-otgnet-dnsmasq",
				}, validators.Command),
				"pre_stop_cmd_remove":  O([]string{}, validators.Options),
				"pre_stop_cmd_append":  O([]string{}, validators.Options),
				"post_stop_cmd":        O([]string{"/bin/true", "post-stop"}, validators.Command),
				"post_stop_cmd_remove": O([]string{}, validators.Options),
				"post_stop_cmd_append": O([]string{}, validators.Options),
			},
		},

		"nbd": Scheme{
			"server": Scheme{
				"unix":              O("/run/kvmd/nbd.sock", validators.AbsPath).U("unix_path"),
				"unix_rm":           O(true, validators.Bool),
				"unix_mode":         O(0o660, validators.UnixMode).H(HintOct),
				"heartbeat":         O(15.0, validators.FloatF01),
				"access_log_format": O(accessLogFormat, validators.StrippedString),
			},
			"device":       O("/dev/kvmd-nbd", validators.AbsPath),
			"use_blkroset": O(false, validators.Bool),
		},

		"ipmi": Scheme{
			"server": Scheme{
				"host":    O("", validators.IPOrHost).E(""),
				"port":    O(623, validators.Port),
				"timeout": O(10.0, validators.FloatF01),
			},
			"auth": Scheme{
				"file": O("/etc/kvmd/ipmipasswd", validators.AbsPath).U("path"),
			},
			"sol": Scheme{
				"device":         O("", validators.AbsPath).E("").U("sol_device_path"),
				"speed":          O(115200, validators.TTYSpeed).U("sol_speed"),
				"select_timeout": O(0.1, validators.FloatF01).U("sol_select_timeout"),
				"proxy_port":     O(0, validators.Port).U("sol_proxy_port"),
			},
		},

		"vnc": Scheme{
			"desired_fps":  O(30, validators.StreamFPS),
			"mouse_output": O("usb", validators.HIDMouseOutput),
			"keymap":       O("/usr/share/kvmd/keymaps/en-us", validators.AbsPath),
			"scroll_rate":  O(4, validators.NumberInt(fp(1), fp(30))),
			"server": Scheme{
				"host":        O("", validators.IPOrHost).E(""),
				"port":        O(5900, validators.Port),
				"max_clients": O(10, validators.IntF1),
				"no_delay":    O(true, validators.Bool),
				"keepalive": Scheme{
					"enabled":  O(true, validators.Bool).U("keepalive_enabled"),
					"idle":     O(10, validators.NumberInt(fp(1), fp(3600))).U("keepalive_idle"),
					"interval": O(3, validators.NumberInt(fp(1), fp(60))).U("keepalive_interval"),
					"count":    O(3, validators.NumberInt(fp(1), fp(10))).U("keepalive_count"),
				},
				"tls": Scheme{
					"ciphers": O("ALL:@SECLEVEL=0", validators.SSLCiphers).E(""),
					"timeout": O(30.0, validators.FloatF01),
					"x509": Scheme{
						"cert": O("/etc/kvmd/vnc/ssl/server.crt", validators.AbsPath).E(""),
						"key":  O("/etc/kvmd/vnc/ssl/server.key", validators.AbsPath).E(""),
					},
				},
			},
			"memsink": Scheme{
				"jpeg": Scheme{
					"sink":             O("", validators.StrippedString).U("obj"),
					"lock_timeout":     O(1.0, validators.FloatF01),
					"wait_timeout":     O(1.0, validators.FloatF01),
					"drop_same_frames": O(1.0, validators.FloatF0),
				},
				"h264": Scheme{
					"sink":             O("", validators.StrippedString).U("obj"),
					"lock_timeout":     O(1.0, validators.FloatF01),
					"wait_timeout":     O(1.0, validators.FloatF01),
					"drop_same_frames": O(0.0, validators.FloatF0),
				},
			},
			"auth": Scheme{
				"vncauth": Scheme{
					"enabled": O(false, validators.Bool).U("vncpass_enabled"),
					"file":    O("/etc/kvmd/vncpasswd", validators.AbsPath).U("vncpass_path"),
				},
				"vencrypt": Scheme{
					"enabled": O(true, validators.Bool).U("vencrypt_enabled"),
				},
			},
		},

		"nginx": Scheme{
			"http": Scheme{
				"ipv4": O("0.0.0.0", validators.IP(true, false)),
				"ipv6": O("::", validators.IP(false, true)),
				"port": O(80, validators.Port),
			},
			"https": Scheme{
				"enabled": O(true, validators.Bool),
				"ipv4":    O("0.0.0.0", validators.IP(true, false)),
				"ipv6":    O("::", validators.IP(false, true)),
				"port":    O(443, validators.Port),
			},
		},

		"janus": Scheme{
			"stun": Scheme{
				"host":          O("stun.l.google.com", validators.IPOrHost).U("stun_host"),
				"port":          O(19302, validators.Port).U("stun_port"),
				"timeout":       O(5.0, validators.FloatF01).U("stun_timeout"),
				"retries":       O(5, validators.IntF1).U("stun_retries"),
				"retries_delay": O(5.0, validators.FloatF01).U("stun_retries_delay"),
			},
			"check": Scheme{
				"interval":      O(10.0, validators.FloatF01).U("check_interval"),
				"retries":       O(5, validators.IntF1).U("check_retries"),
				"retries_delay": O(5.0, validators.FloatF01).U("check_retries_delay"),
			},
			"cmd": O([]string{
				"/usr/bin/janus",
				"--disable-colors",
				"--plugins-folder=/usr/lib/ustreamer/janus",
				"--configs-folder=/etc/kvmd/janus",
				"--interface={src_ip}",
				"{o_stun_server}",
			}, validators.Command),
			"cmd_remove": O([]string{}, validators.Options),
			"cmd_append": O([]string{}, validators.Options),
		},

		"watchdog": Scheme{
			"rtc":      O(0, validators.IntF0),
			"timeout":  O(300, validators.IntF1),
			"interval": O(30, validators.IntF1),
		},

		"oled": Scheme{
			"width":       O(128, validators.IntF1),
			"height":      O(32, validators.IntF1),
			"rotate":      O(0, validators.NumberInt(fp(0), fp(3))),
			"fahrenheit":  O(false, validators.Bool),
			"credentials": O("/run/kvmd/creds.json", validators.AbsPath),
			"contrast": Scheme{
				"low":    O(1, validators.NumberInt(fp(0), fp(255))),
				"normal": O(64, validators.NumberInt(fp(0), fp(255))),
			},
		},
	}
}

func inquiryString(product string) Scheme {
	return Scheme{
		"vendor":   O(nil, validators.StrippedString).N(nil),
		"product":  O(product, validators.StrippedString),
		"revision": O("1.00", validators.StrippedString),
	}
}
