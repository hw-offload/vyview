package mlab

import (
	v2 "github.com/m-lab/locate/api/v2"
)

func validTargetFixture() []v2.Target {
	return []v2.Target{{
		Machine: "mlab1.example", Hostname: "ndt.example", Location: &v2.Location{City: "Example City", Country: "US"},
		URLs: map[string]string{
			downloadURLKey: "wss://ndt.example:444/ndt/v7/download?access_token=target-secret&keep=yes",
			uploadURLKey:   "wss://ndt.example:444/ndt/v7/upload?access_token=target-secret&keep=yes",
		},
	}}
}
