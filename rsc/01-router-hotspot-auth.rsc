
/interface/veth/add \
    name=veth-hotspot-auth \
    address=10.0.20.6/24 \
    gateway=10.0.20.1 \
    comment="hotspot-auth container veth (Google sign-in for guest hotspot)"

/interface/bridge/port/add \
    bridge=bridge-containers \
    interface=veth-hotspot-auth

/container/envs/add list=hotspot-auth key="DOMAIN"             value="wifi.example.com"
/container/envs/add list=hotspot-auth key="ROUTER_URL"         value="http://10.0.20.1"
/container/envs/add list=hotspot-auth key="ROUTER_USER"        value="hotspot-auth"
/container/envs/add list=hotspot-auth key="HOTSPOT_LOGIN_URL"  value="http://login.guest.lan/login"
/container/envs/add list=hotspot-auth key="LOGIN_METHOD"       value="get"
/container/envs/add list=hotspot-auth key="UM_GROUP"           value="guests"
/container/envs/add list=hotspot-auth key="UM_PROFILE"         value="guest-basic"
/container/envs/add list=hotspot-auth key="AWS_DEFAULT_REGION" value="us-east-1"
/container/envs/add list=hotspot-auth key="TZ"                 value="Europe/London"

/container/mounts/add \
    list=hotspot-auth \
    src=/storage/container-data/hotspot-auth/data \
    dst=/data \
    mode=rw

/container/add \
    file=storage/hotspot-auth-arm64.tar \
    interface=veth-hotspot-auth \
    envlists=hotspot-auth \
    mountlists=hotspot-auth \
    hostname=hotspot-auth \
    dns=10.0.20.1,8.8.8.8 \
    root-dir=storage/containers/hotspot-auth \
    cmd=/hotspot-auth \
    start-on-boot=yes \
    restart-policy=on-failure \
    logging=yes \
    comment="Google sign-in service for the guest hotspot (wifi.example.com)"

/container/start [find where hostname="hotspot-auth"]

