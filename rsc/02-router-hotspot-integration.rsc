
/ip/dns/static/add \
    name="wifi.example.com" \
    type=A \
    address=10.0.20.6 \
    ttl=5m \
    comment="split-DNS: guests reach the hotspot-auth container directly"
/ip/dns/cache/flush

/ip/firewall/address-list/add list=hotspot-walled address=10.0.20.6          comment="hotspot-auth: container"
/ip/firewall/address-list/add list=hotspot-walled address=accounts.google.com    comment="hotspot-auth: google sign-in"
/ip/firewall/address-list/add list=hotspot-walled address=accounts.youtube.com   comment="hotspot-auth: google sign-in (session sync)"
/ip/firewall/address-list/add list=hotspot-walled address=ssl.gstatic.com        comment="hotspot-auth: google sign-in assets"
/ip/firewall/address-list/add list=hotspot-walled address=www.gstatic.com        comment="hotspot-auth: google sign-in assets"
/ip/firewall/address-list/add list=hotspot-walled address=fonts.gstatic.com      comment="hotspot-auth: google sign-in assets"
/ip/firewall/address-list/add list=hotspot-walled address=fonts.googleapis.com   comment="hotspot-auth: google sign-in assets"
/ip/firewall/address-list/add list=hotspot-walled address=apis.google.com        comment="hotspot-auth: google sign-in scripts"
/ip/firewall/address-list/add list=hotspot-walled address=lh3.googleusercontent.com comment="hotspot-auth: google account avatars"

/ip/firewall/nat/add \
    chain=dstnat action=accept \
    src-address=10.0.4.0/24 \
    dst-address-list=hotspot-walled \
    place-before=0 \
    comment="hotspot-auth: walled garden bypasses hotspot redirect"

/ip/firewall/filter/add \
    chain=forward action=accept \
    src-address=10.0.4.0/24 \
    dst-address-list=hotspot-walled \
    place-before=0 \
    comment="hotspot-auth: walled garden forward (guest -> walled)"

/ip/firewall/filter/add \
    chain=forward action=accept \
    dst-address=10.0.4.0/24 \
    src-address-list=hotspot-walled \
    connection-state=established,related \
    place-before=0 \
    comment="hotspot-auth: walled garden forward (walled -> guest, replies)"

