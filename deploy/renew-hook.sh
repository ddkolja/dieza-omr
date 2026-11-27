#!/bin/sh
case " $RENEWED_DOMAINS " in
  *" omr.dieza.net "*) /usr/sbin/nginx -t && /bin/systemctl reload nginx ;;
esac
