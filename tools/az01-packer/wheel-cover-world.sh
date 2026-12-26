# Sandbox only, never shipped (TIDAL_WORLD of tidal-stems-sandbox.sh, with TIDAL_COVERS=1): #584, NetEase's cover server as it answered on 2026-12-26: a
# PNG that it calls image/jpg for one song in four, some of them larger than 512 KB, and a JPEG when it is asked for one (wheel-cover-server.py).
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=p1.music.126.net -addext subjectAltName=DNS:p1.music.126.net \
    -keyout "$O/cover.key" -out "$O/cover.pem" 2> /dev/null
bundle=$R$(chroot "$R" /bin/readlink -f /etc/ssl/certs/ca-certificates.crt)
cat "$bundle" "$O/cover.pem" > "$O/bundle.pem"
mount --bind "$O/bundle.pem" "$bundle"
echo '127.0.0.1 p1.music.126.net' >> "$O/hosts"
grep -q p1.music "$R/etc/hosts" || { umount "$R/etc/hosts" 2> /dev/null || true; cp --remove-destination "$O/hosts" "$R/etc/hosts"; }
python3 "$HERE/wheel-cover-server.py" "$O/cover.pem" "$O/cover.key" "$O/covers.log" 2> "$O/cover-server.err" &
sleep 2
