#!/usr/bin/env bash

#---------------------------------------------------------------------------------------------#
# NOTE: This script was tested only on Ubuntu 20.04+ and Certbot                              #
#                                                                                             #
# PLEASE ADJUST ALL VARIABLES TO FIT YOUR NEEDS!!!                                            #
#                                                                                             #
# This script is intended to be used with systemd user units                                  #
#                                                                                             #
# To use this script follow this instructions:                                                #
#   1. Create a scripts folder inside the `/etc/letsencrypt` directory with:                  #
#       mkdir -p /etc/letsencrypt/scripts                                                     #
#                                                                                             #
#   2. Place this script inside that folder and name it `loungechat`                          #
#                                                                                             #
#   3. Make it executable with:                                                               #
#       chmod +x /etc/letsencrypt/scripts/loungechat                                          #
#                                                                                             #
#   4. Request a certificate that will call the script as a deploy-hook with:                 #
#       certbot -d loungechat.domain.tld --deploy-hook /etc/letsencrypt/scripts/loungechat    #
#                                                                                             #
#   5. From now on, whenever the certificate is renewed, LoungeChat will automatically        #
#      have a valid certificate all the time.                                                 #
#                                                                                             #
#   6. Enjoy!                                                                                 #
#---------------------------------------------------------------------------------------------#

#----------------------#
# Domain or Sub Domain #
#----------------------#
loungechatDomain="lounge.example.org"

#-------------------------#
# User running LoungeChat #
#-------------------------#
loungechatUser="chat"

#--------------------------------------#
# Group of the user running LoungeChat #
#--------------------------------------#
loungechatGroup="chat"

#---------------------------------------#
# Where should be the fullchain.pem and #
# privkey.pem files be placed?          #
#---------------------------------------#
loungechatTLS="/home/${loungechatUser}/loungechat/certs"

#--------------------------------------------------------------------------------------------------------------#
#                     Don't edit anything below unless you know exactly what you're doing.                     #
# If you touch the code below and then complain the script "suddenly stopped working" I'll touch you at night. #
#--------------------------------------------------------------------------------------------------------------#
case "$(basename "$RENEWED_LINEAGE")" in
	"$loungechatDomain")
	# Create the destination folder if it's missing (only the user can read it)
	install -d -o "$loungechatUser" -g "$loungechatGroup" -m 700 -- "$loungechatTLS" &&
	# Let's copy the PEM files
	cp -f -- "${RENEWED_LINEAGE}/privkey.pem" "${RENEWED_LINEAGE}/fullchain.pem" "$loungechatTLS" &&
	# Fix permissions
	chown -- "${loungechatUser}:${loungechatGroup}" "${loungechatTLS}/fullchain.pem" "${loungechatTLS}/privkey.pem" &&
	# chmod the files with 600
	chmod -- 600 "${loungechatTLS}/fullchain.pem" "${loungechatTLS}/privkey.pem" &&
	# Print a success message
	printf "\n\nLoungeChat certificate renewed successfully\n\n"
    ;;
esac