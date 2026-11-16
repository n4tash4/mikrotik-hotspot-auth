:local hn "hotspot-auth"
:local n 0

/container stop [find where hostname=$hn]
:while ([:len [/container find where hostname=$hn and !stopped]] > 0 && $n < 60) do={ :delay 1s; :set n ($n + 1) }

/container remove [find where hostname=$hn]
:set n 0
:while ([:len [/container find where hostname=$hn]] > 0 && $n < 60) do={ :delay 1s; :set n ($n + 1) }

/container add file=storage/hotspot-auth-arm64.tar interface=veth-hotspot-auth \
    envlists=hotspot-auth mountlists=hotspot-auth hostname=$hn \
    dns=10.0.20.1 root-dir=/storage/containers/hotspot-auth \
    cmd=/hotspot-auth start-on-boot=yes restart-policy=on-failure logging=yes \
    comment="hotspot-auth (wifi.example.com)"
:set n 0
:while ([:len [/container find where hostname=$hn and stopped]] = 0 && $n < 300) do={ :delay 1s; :set n ($n + 1) }

/container start [find where hostname=$hn]
:log info ("hotspot-auth: redeployed, extracted after " . $n . "s")
