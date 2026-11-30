
/ip/dns/static/add \
    name="wifi.example.com" \
    type=A \
    address=10.0.20.6 \
    ttl=5m \
    comment="split-DNS: guests reach the hotspot-auth container directly"
/ip/dns/cache/flush

/ip/firewall/address-list/add list=hotspot-walled address=10.0.20.6          comment="hotspot-auth: container"
/ip/firewall/address-list/add list=hotspot-walled address=accounts.google.com    comment="hotspot-auth: google sign-in"
/ip/firewall/address-list/add list=hotspot-walled address=accounts.google.co.uk comment="hotspot-auth: google sign-in (UK ccTLD cookie step after login)"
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

# -----------------------------------------------------------------------------
# D. Whole Google domains, pre-login (wildcards)
# -----------------------------------------------------------------------------
# Address lists cannot hold wildcards. A DNS FWD entry with match-subdomain and
# address-list adds every address the router resolves for *.<domain> to the list.
# Guests use the router for DNS, so they connect to the addresses it added.
# Without these, Google asked for a g.co/sc security check on every sign-in.
/ip/dns/static/add type=FWD name=gstatic.com           match-subdomain=yes forward-to=8.8.8.8 address-list=hotspot-walled comment="hotspot-auth: walled *.gstatic.com"
/ip/dns/static/add type=FWD name=googleapis.com        match-subdomain=yes forward-to=8.8.8.8 address-list=hotspot-walled comment="hotspot-auth: walled *.googleapis.com"
/ip/dns/static/add type=FWD name=googleusercontent.com match-subdomain=yes forward-to=8.8.8.8 address-list=hotspot-walled comment="hotspot-auth: walled *.googleusercontent.com"

# -----------------------------------------------------------------------------
# E. Remember approved devices (MAC login) + 30-day cookie
# -----------------------------------------------------------------------------
# On an approved sign-in the service adds a User Manager account named after the
# device MAC (password = MAC, comment "device-of:<owner email>"). With mac login
# on, the hotspot logs that device in by itself next time: no portal, no Google.
/ip/hotspot/profile/set [find name="guest-radius"] \
    login-by=mac,cookie,http-pap \
    mac-auth-mode=mac-as-username-and-password \
    http-cookie-lifetime=30d

# Device accounts follow their owner: disabling (or deleting) the owner disables
# their devices within a minute, and re-enabling the owner re-enables them.
/system/script/add name="hotspot-auth-device-sync" policy=read,write \
    comment="hotspot-auth: remembered devices follow their owner's enabled/disabled state" \
    source=":foreach d in=[/user-manager user find where comment~\"^device-of:\"] do={\
    \n  :local c [/user-manager user get \$d comment]\
    \n  :local owner [:pick \$c 10 [:len \$c]]\
    \n  :local o [/user-manager user find where name=\$owner]\
    \n  :local want true\
    \n  :if ([:len \$o] > 0) do={ :set want [/user-manager user get \$o disabled] }\
    \n  :if ([/user-manager user get \$d disabled] != \$want) do={\
    \n    /user-manager user set \$d disabled=\$want\
    \n    :log info (\"hotspot-auth-device-sync: \" . [/user-manager user get \$d name] . \" (\" . \$owner . \") disabled=\" . \$want)\
    \n  }\
    \n}"
/system/scheduler/add name="hotspot-auth-device-sync" interval=1m start-time=startup \
    on-event="/system script run hotspot-auth-device-sync" policy=read,write \
    comment="hotspot-auth: remembered devices follow their owner"
