# Cage-Joey landing page and update server. The image carries exactly one
# staged release (releases/, see scripts/stage-release.mjs); rolling back means
# deploying an older image tag.
FROM nginx:1.27-alpine

COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY web/ /usr/share/nginx/html/
COPY releases/ /usr/share/nginx/html/releases/

EXPOSE 80
