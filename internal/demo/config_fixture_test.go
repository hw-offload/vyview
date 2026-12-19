package demo

import "github.com/hw-offload/vyview/internal/vyosconfig"

// Keep the fixture independent of the workstation's configuration and CLI.
var fixtureTree = vyosconfig.Parse(`container {
 name adguard {
  image docker.io/adguard/adguardhome:v0.107.55
  network services {
   address 172.16.10.2
  }
  port dns {
   destination 53
   protocol udp
   source 53
  }
 }
 name homeassistant {
  environment MQTT_PASSWORD {
   value SUPER-SECRET-MQTT
  }
  environment TZ {
   value Europe/Amsterdam
  }
  image ghcr.io/home-assistant/home-assistant:2026.1
  network iot {
   address 192.168.50.20
  }
 }
 name node-exporter {
  allow-host-networks
  image quay.io/prometheus/node-exporter:v1.9.1
 }
 name speedtest {
  image docker.io/openspeedtest/latest:2.0
  network services {
   address 172.16.10.4
  }
 }
 name unifi {
  image docker.io/jacobalberty/unifi:v9.0
  network services {
   address 172.16.10.3
  }
  port https {
   destination 8443
   protocol tcp
   source 8443
  }
 }
 network iot {
  prefix 192.168.50.0/24
  type {
   macvlan {
    mode bridge
    parent eth3
   }
  }
 }
 network services {
  prefix 172.16.10.0/24
 }
}
interfaces {
 ethernet eth0 {
  address 203.0.113.42/24
 }
 ethernet eth3 {
  description Lab
 }
 wireguard wg0 {
  description VPN
 }
}
firewall {
 zone WAN {
  default-action drop
 }
}
protocols {
 static {
  route 0.0.0.0/0 {
   next-hop 203.0.113.1 {
   }
  }
 }
}
qos {
 interface eth0 {
 }
}
service {
 dhcp-server {
  shared-network-name LAN {
  }
 }
 ntp {
  server 192.0.2.123 {
  }
 }
}
system {
 host-name demo-router
}`)
