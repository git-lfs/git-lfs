#!/usr/bin/env bash

. "$(dirname "$0")/testlib.sh"

ensure_git_version_isnt $VERSION_LOWER "2.3.0"

export CREDSDIR="$REMOTEDIR/creds-credentials"
setup_creds

begin_test "credentials with url-specific helper skips askpass"
(
  set -e

  reponame="url-specific-helper"
  setup_remote_repo "$reponame"

  clone_repo "$reponame" "$reponame"
  git config credential.useHttpPath false
  git config credential.helper ""
  git config credential.$GITSERVER.helper "lfstest"

  git lfs track "*.dat"
  echo "hello" > a.dat

  git add .gitattributes a.dat
  git commit -m "initial commit"

  # askpass is skipped
  GIT_ASKPASS="lfs-bad-cmd" GIT_TRACE=1 git push origin main 2>&1 | tee push.log

  [ 0 -eq "$(grep -c "filling with GIT_ASKPASS" push.log)" ]
)
end_test

begin_test "credentials without useHttpPath, with bad path password"
(
  set -e

  reponame="no-httppath-bad-password"
  setup_remote_repo "$reponame"

  printf ":path:wrong" > "$CREDSDIR/127.0.0.1--$reponame"

  clone_repo "$reponame" without-path
  git config credential.useHttpPath false
  git checkout -b without-path

  git lfs track "*.dat" 2>&1 | tee track.log
  grep "Tracking \"\*.dat\"" track.log

  printf "a" > a.dat
  git add a.dat
  git add .gitattributes
  git commit -m "add a.dat"

  GIT_TRACE=1 git push origin without-path 2>&1 | tee push.log
  grep "Uploading LFS objects: 100% (1/1), 1 B" push.log

  echo "approvals:"
  [ 1 -eq "$(grep -c "creds: git credential approve" push.log)" ]
  echo "fills:"
  [ 1 -eq "$(grep -c "creds: git credential fill" push.log)" ]

  echo "credential calls have no path:"
  credcalls="$(grep "creds: git credential" push.log)"
  [ 0 -eq "$(echo "$credcalls" | grep -c "no-httppath-bad-password")" ]
  expected="$(echo "$credcalls" | wc -l)"
  [ "$expected" -eq "$(printf "%s" "$credcalls" | grep -c '", "")')" ]
)
end_test

begin_test "credentials with url-specific useHttpPath, with bad path password"
(
  set -e

  reponame="url-specific-httppath-bad-password"
  setup_remote_repo "$reponame"

  printf ":path:wrong" > "$CREDSDIR/127.0.0.1--$reponame"

  clone_repo "$reponame" with-url-specific-path
  git config credential.$GITSERVER.useHttpPath false
  git config lfs.locksverify false
  git checkout -b without-path

  git lfs track "*.dat" 2>&1 | tee track.log
  grep "Tracking \"\*.dat\"" track.log

  printf "a" > a.dat
  git add a.dat
  git add .gitattributes
  git commit -m "add a.dat"

  GIT_TRACE=1 git push origin without-path 2>&1 | tee push.log
  grep "Uploading LFS objects: 100% (1/1), 1 B" push.log

  echo "approvals:"
  [ 1 -eq "$(grep -c "creds: git credential approve" push.log)" ]
  echo "fills:"
  [ 1 -eq "$(grep -c "creds: git credential fill" push.log)" ]
)
end_test

begin_test "credentials with useHttpPath, with wrong password"
(
  set -e

  reponame="httppath-bad-password"
  setup_remote_repo "$reponame"

  printf ":path:wrong" > "$CREDSDIR/127.0.0.1--$reponame"

  clone_repo "$reponame" with-path-wrong-pass
  git checkout -b with-path-wrong-pass

  git lfs track "*.dat" 2>&1 | tee track.log
  grep "Tracking \"\*.dat\"" track.log

  contents="a"
  contents_oid=$(calc_oid "$contents")

  printf "%s" "$contents" > a.dat
  git add a.dat
  git add .gitattributes
  git commit -m "add a.dat"

  GIT_TRACE=1 git push origin with-path-wrong-pass 2>&1 | tee push.log
  [ 0 -eq "$(grep -c "Uploading LFS objects: 100% (1/1)" push.log)" ]

  # Requests to both the Locking API and the Batch API should receive 403s.
  [ 1 -eq "$(grep -c "Authorization error: $GITSERVER/$reponame.*/locks/verify" push.log)" ]
  [ 1 -eq "$(grep -c "batch response: Authorization error: $GITSERVER/$reponame" push.log)" ]

  [ 0 -eq "$(grep -c "creds: git credential approve" push.log)" ]
  [ 2 -eq "$(grep -c "creds: git credential fill" push.log)" ]

  refute_server_object "$reponame" "$contents_oid"
)
end_test

begin_test "credentials with useHttpPath, with wrong password and 401 response"
(
  set -e

  reponame="httppath-bad-password-401-unauth"
  setup_remote_repo "$reponame"

  printf ":path:wrong" > "$CREDSDIR/127.0.0.1--$reponame"

  clone_repo "$reponame" with-path-wrong-pass-401-unauth
  git checkout -b with-path-wrong-pass-401-unauth

  git lfs track "*.dat"

  contents="a"
  contents_oid="$(calc_oid "$contents")"
  printf "%s" "$contents" >a.dat

  git add .gitattributes a.dat
  git commit -m "initial commit"

  GIT_TRACE=1 git push origin with-path-wrong-pass-401-unauth 2>&1 | tee push.log
  [ 0 -eq "$(grep -c "Uploading LFS objects: 100% (1/1), 1 B" push.log)" ]

  # Requests to both the Locking API and the Batch API should receive 401s
  # until the maximum number of authentication attempts is reached for both.
  [ 2 -eq "$(grep -c "api: too many authentication attempts" push.log)" ]
  [ 1 -eq "$(grep -c "batch response: too many authentication attempts" push.log)" ]

  # Note that the first request to the Locking API is made without an
  # Authorization header, so no credentials are retrieved for that request
  # and it is not counted toward the authentication attempt limit.
  [ 0 -eq "$(grep -c "creds: git credential approve" push.log)" ]
  [ 6 -eq "$(grep -c "creds: git credential fill" push.log)" ]

  refute_server_object "$reponame" "$contents_oid"
)
end_test

begin_test "credentials with useHttpPath, with correct password"
(
  set -e

  reponame="$(basename "$0" ".sh")"
  setup_remote_repo "$reponame"

  printf ":path:$reponame" > "$CREDSDIR/127.0.0.1--$reponame"

  clone_repo "$reponame" with-path-correct-pass
  git checkout -b with-path-correct-pass

  git lfs track "*.dat" 2>&1 | tee track.log
  grep "Tracking \"\*.dat\"" track.log

  # creating new branch does not re-send any objects existing on other
  # remote branches anymore, generate new object, different from prev tests
  contents="b"
  contents_oid=$(calc_oid "$contents")

  printf "%s" "$contents" > b.dat
  git add b.dat
  git add .gitattributes
  git commit -m "add b.dat"

  GIT_TRACE=1 git push origin with-path-correct-pass 2>&1 | tee push.log
  grep "Uploading LFS objects: 100% (1/1), 1 B" push.log
  echo "approvals:"
  [ 1 -eq "$(grep -c "creds: git credential approve" push.log)" ]
  echo "fills:"
  [ 1 -eq "$(grep -c "creds: git credential fill" push.log)" ]
  echo "credential calls have path:"
  credcalls="$(grep "creds: git credential" push.log)"
  [ 0 -eq "$(echo "$credcalls" | grep -c '", "")')" ]
  expected="$(echo "$credcalls" | wc -l)"
  [ "$expected" -eq "$(printf "%s" "$credcalls" | grep -c "t-credentials")" ]
)
end_test

begin_test "credentials send wwwauth[] by default"
(
  set -e
  ensure_git_version_isnt $VERSION_LOWER "2.41.0"
  export LFS_TEST_CREDS_WWWAUTH=required

  reponame="$(basename "$0" ".sh")-wwwauth-required"
  setup_remote_repo "$reponame"

  printf ":path:$reponame" > "$CREDSDIR/127.0.0.1--$reponame"

  clone_repo "$reponame" "$reponame"
  git checkout -b new-branch

  git lfs track "*.dat" 2>&1 | tee track.log
  grep "Tracking \"\*.dat\"" track.log

  # creating new branch does not re-send any objects existing on other
  # remote branches anymore, generate new object, different from prev tests
  contents="b"
  contents_oid=$(calc_oid "$contents")

  printf "%s" "$contents" > b.dat
  git add b.dat
  git add .gitattributes
  git commit -m "add b.dat"

  GIT_TERMINAL_PROMPT=0 GIT_TRACE=1 git push origin new-branch 2>&1 | tee push.log
  grep "Uploading LFS objects: 100% (1/1), 1 B" push.log
  echo "approvals:"
  [ 1 -eq "$(grep -c "creds: git credential approve" push.log)" ]
  echo "fills:"
  [ 1 -eq "$(grep -c "creds: git credential fill" push.log)" ]
  echo "credential calls have path:"
  credcalls="$(grep "creds: git credential" push.log)"
  [ 0 -eq "$(echo "$credcalls" | grep -c '", "")')" ]
  expected="$(echo "$credcalls" | wc -l)"
  [ "$expected" -eq "$(printf "%s" "$credcalls" | grep -c "t-credentials")" ]
)
end_test

begin_test "credentials sends wwwauth[] and fails with finicky helper"
(
  set -e
  ensure_git_version_isnt $VERSION_LOWER "2.41.0"
  export LFS_TEST_CREDS_WWWAUTH=forbidden

  reponame="$(basename "$0" ".sh")-wwwauth-forbidden-finicky"
  setup_remote_repo "$reponame"

  printf ":path:$reponame" > "$CREDSDIR/127.0.0.1--$reponame"

  clone_repo "$reponame" "$reponame"
  git checkout -b new-branch

  git lfs track "*.dat" 2>&1 | tee track.log
  grep "Tracking \"\*.dat\"" track.log

  # creating new branch does not re-send any objects existing on other
  # remote branches anymore, generate new object, different from prev tests
  contents="b"
  contents_oid=$(calc_oid "$contents")

  printf "%s" "$contents" > b.dat
  git add b.dat
  git add .gitattributes
  git commit -m "add b.dat"

  GIT_TERMINAL_PROMPT=0 GIT_TRACE=1 git push origin new-branch 2>&1 | tee push.log
  echo "approvals:"
  [ 0 -eq "$(grep -c "creds: git credential approve" push.log)" ]
  echo "fills:"
  [ 2 -eq "$(grep -c "creds: git credential fill" push.log)" ]
)
end_test

begin_test "credentials skips wwwauth[] with option"
(
  set -e
  ensure_git_version_isnt $VERSION_LOWER "2.41.0"
  export LFS_TEST_CREDS_WWWAUTH=forbidden

  reponame="$(basename "$0" ".sh")-wwwauth-skip"
  setup_remote_repo "$reponame"
  git config --global credential.$GITSERVER.skipwwwauth true

  printf ":path:$reponame" > "$CREDSDIR/127.0.0.1--$reponame"

  clone_repo "$reponame" "$reponame"
  git checkout -b new-branch

  git lfs track "*.dat" 2>&1 | tee track.log
  grep "Tracking \"\*.dat\"" track.log

  # creating new branch does not re-send any objects existing on other
  # remote branches anymore, generate new object, different from prev tests
  contents="b"
  contents_oid=$(calc_oid "$contents")

  printf "%s" "$contents" > b.dat
  git add b.dat
  git add .gitattributes
  git commit -m "add b.dat"

  GIT_TERMINAL_PROMPT=0 GIT_TRACE=1 git push origin new-branch 2>&1 | tee push.log
  grep "Uploading LFS objects: 100% (1/1), 1 B" push.log
  echo "approvals:"
  [ 1 -eq "$(grep -c "creds: git credential approve" push.log)" ]
  echo "fills:"
  [ 1 -eq "$(grep -c "creds: git credential fill" push.log)" ]
  echo "credential calls have path:"
  credcalls="$(grep "creds: git credential" push.log)"
  [ 0 -eq "$(echo "$credcalls" | grep -c '", "")')" ]
  expected="$(echo "$credcalls" | wc -l)"
  [ "$expected" -eq "$(printf "%s" "$credcalls" | grep -c "t-credentials")" ]
)
end_test

begin_test "credentials can authenticate with Bearer auth"
(
  set -e
  git credential capability </dev/null | grep "capability authtype" || exit 0

  reponame="auth-bearer-token"
  setup_remote_repo "$reponame"

  printf "Bearer::token" > "$CREDSDIR/127.0.0.1--$reponame"

  clone_repo "$reponame" "$reponame"
  git checkout -b new-branch

  git lfs track "*.dat" 2>&1 | tee track.log
  grep "Tracking \"\*.dat\"" track.log

  contents="b"

  printf "%s" "$contents" > b.dat
  git add b.dat
  git add .gitattributes
  git commit -m "add b.dat"

  GIT_TERMINAL_PROMPT=0 GIT_TRACE=1 GIT_TRANSFER_TRACE=1 GIT_CURL_VERBOSE=1 git push origin new-branch 2>&1 | tee push.log
  grep "Uploading LFS objects: 100% (1/1), 1 B" push.log
  [ 1 -eq "$(grep -c "creds: git credential approve" push.log)" ]
  [ 1 -eq "$(grep -c "creds: git credential fill" push.log)" ]
)
end_test

begin_test "credentials can authenticate with multistage auth"
(
  set -e
  [ $(git credential capability </dev/null | grep -c -E "capability (authtype|state)") -eq 2 ] || exit 0

  reponame="auth-multistage-token"
  setup_remote_repo "$reponame"

  printf 'Multistage::cred2of2:state1:state2:\n' >"$CREDSDIR/127.0.0.1--$reponame"
  # Note that the entry with the empty, generic "match state" value in the
  # fourth field must be ordered after all other entries so that it does not
  # always match the current request.
  printf 'Multistage::cred1of2::state1:true\n' >>"$CREDSDIR/127.0.0.1--$reponame"

  clone_repo "$reponame" "$reponame"
  git checkout -b new-branch

  git lfs track "*.dat" 2>&1 | tee track.log
  grep "Tracking \"\*.dat\"" track.log

  contents="b"

  printf "%s" "$contents" > b.dat
  git add b.dat
  git add .gitattributes
  git commit -m "add b.dat"

  GIT_TERMINAL_PROMPT=0 GIT_TRACE=1 GIT_TRANSFER_TRACE=1 GIT_CURL_VERBOSE=1 git push origin new-branch 2>&1 | tee push.log
  grep "Uploading LFS objects: 100% (1/1), 1 B" push.log

  [ 1 -eq "$(grep -c "creds: git credential approve" push.log)" ]
  [ 2 -eq "$(grep -c "creds: git credential fill" push.log)" ]
)
end_test

begin_test "credentials with multistage auth loop fails"
(
  set -e
  [ $(git credential capability </dev/null | grep -c -E "capability (authtype|state)") -eq 2 ] || exit 0

  reponame="auth-multistage-loop"
  setup_remote_repo "$reponame"

  # Note that we define an endless transition from "state1" to "state1"
  # so our git-credential-lfstest utility will simulate an invalid
  # credential helper.
  printf 'Multistage::cred1of2:state1:state1:true\n' >"$CREDSDIR/127.0.0.1--$reponame"
  # Note that the entry with the empty, generic "match state" value in the
  # fourth field must be ordered after all other entries so that it does not
  # always match the current request.
  printf 'Multistage::cred1of2::state1:true\n' >>"$CREDSDIR/127.0.0.1--$reponame"

  clone_repo "$reponame" "$reponame"
  git checkout -b new-branch

  git lfs track "*.dat"

  contents="b"
  contents_oid="$(calc_oid "$contents")"
  printf "%s" "$contents" >b.dat

  git add .gitattributes b.dat
  git commit -m "initial commit"

  GIT_TERMINAL_PROMPT=0 GIT_TRACE=1 GIT_TRANSFER_TRACE=1 GIT_CURL_VERBOSE=1 git push origin new-branch 2>&1 | tee push.log
  [ 0 -eq "$(grep -c "Uploading LFS objects: 100% (1/1)" push.log)" ]

  # Requests to both the Locking API and the Batch API should receive 401s
  # until the maximum number of authentication attempts is reached for both.
  [ 2 -eq "$(grep -c "api: too many authentication attempts" push.log)" ]
  [ 1 -eq "$(grep -c "batch response: too many authentication attempts" push.log)" ]

  # Note that the first request to the Locking API is made without an
  # Authorization header, so no credentials are retrieved for that request
  # and it is not counted toward the authentication attempt limit.
  [ 6 -eq "$(grep -c "Authorization: Multistage cred1" push.log)" ]

  [ 0 -eq "$(grep -c "creds: git credential approve" push.log)" ]
  [ 6 -eq "$(grep -c "creds: git credential fill" push.log)" ]

  refute_server_object "$reponame" "$contents_oid"
)
end_test

begin_test "credentials with multistage auth above limit fails and resets"
(
  set -e
  [ $(git credential capability </dev/null | grep -c -E "capability (authtype|state)") -eq 2 ] || exit 0

  reponame="auth-multistage-limit-reset"
  setup_remote_repo "$reponame"

  printf 'Multistage::cred4of4:state3:state4:true\n' >>"$CREDSDIR/127.0.0.1--$reponame"
  printf 'Multistage::cred3of4:state2:state3:true\n' >>"$CREDSDIR/127.0.0.1--$reponame"
  printf 'Multistage::cred2of4:state1:state2:true\n' >>"$CREDSDIR/127.0.0.1--$reponame"
  # Note that the entry with the empty, generic "match state" value in the
  # fourth field must be ordered after all other entries so that it does not
  # always match the current request.
  printf 'Multistage::cred1of4::state1:true\n' >>"$CREDSDIR/127.0.0.1--$reponame"

  clone_repo "$reponame" "$reponame"
  git checkout -b new-branch

  git lfs track "*.dat"

  contents="b"
  contents_oid="$(calc_oid "$contents")"
  printf "%s" "$contents" >b.dat

  git add .gitattributes b.dat
  git commit -m "initial commit"

  GIT_TERMINAL_PROMPT=0 GIT_TRACE=1 GIT_TRANSFER_TRACE=1 GIT_CURL_VERBOSE=1 git push origin new-branch 2>&1 | tee push.log
  [ 0 -eq "$(grep -c "Uploading LFS objects: 100% (1/1)" push.log)" ]

  # Requests to both the Locking API and the Batch API should receive 401s
  # until the maximum number of authentication attempts is reached for both.
  [ 2 -eq "$(grep -c "api: too many authentication attempts" push.log)" ]
  [ 1 -eq "$(grep -c "batch response: too many authentication attempts" push.log)" ]

  # Note that the first request to the Locking API is made without an
  # Authorization header, so no credentials are retrieved for that request
  # and it is not counted toward the authentication attempt limit.
  [ 2 -eq "$(grep -c "Authorization: Multistage cred1of4" push.log)" ]
  [ 2 -eq "$(grep -c "Authorization: Multistage cred2of4" push.log)" ]
  [ 2 -eq "$(grep -c "Authorization: Multistage cred3of4" push.log)" ]
  [ 0 -eq "$(grep -c "Authorization: Multistage cred4of4" push.log)" ]

  [ 0 -eq "$(grep -c "creds: git credential approve" push.log)" ]
  [ 6 -eq "$(grep -c "creds: git credential fill" push.log)" ]

  refute_server_object "$reponame" "$contents_oid"
)
end_test

begin_test "git credential"
(
  set -e

  printf ":git:server" > "$CREDSDIR/credential-test.com"
  printf ":git:path" > "$CREDSDIR/credential-test.com--some-path"
  # Note that the entry with the empty, generic "match state" value in the
  # fourth field must be ordered after all other entries so that it does not
  # always match the current request.
  printf 'Multistage::bazquux:state1:state2:\nMultistage::foobar::state1:true' > "$CREDSDIR/example.com"

  mkdir empty
  cd empty
  git init

  echo "protocol=http
host=credential-test.com
path=some/path" | GIT_TERMINAL_PROMPT=0 git credential fill > cred.log
  cat cred.log

  expected="protocol=http
host=credential-test.com
path=some/path
username=git
password=path"

  [ "$expected" = "$(cat cred.log)" ]

  git config credential.useHttpPath false

  echo "protocol=http
host=credential-test.com" | GIT_TERMINAL_PROMPT=0 git credential fill > cred.log
  cat cred.log

  expected="protocol=http
host=credential-test.com
username=git
password=server"
  [ "$expected" = "$(cat cred.log)" ]

  echo "protocol=http
host=credential-test.com
path=some/path" | GIT_TERMINAL_PROMPT=0 git credential fill > cred.log
  cat cred.log

  expected="protocol=http
host=credential-test.com
username=git
password=server"

  [ "$expected" = "$(cat cred.log)" ]

  [ $(git credential capability </dev/null | grep -c -E "capability (authtype|state)") -eq 2 ] || exit 0

  echo "capability[]=authtype
capability[]=state
protocol=http
host=example.com" | GIT_TERMINAL_PROMPT=0 git credential fill > cred.log
  cat cred.log

  expected="capability[]=authtype
capability[]=state
authtype=Multistage
credential=foobar
protocol=http
host=example.com
continue=1
state[]=lfstest:state1"

  [ "$expected" = "$(cat cred.log)" ]

  echo "capability[]=authtype
capability[]=state
protocol=http
host=example.com
state[]=lfstest:state1" | GIT_TERMINAL_PROMPT=0 git credential fill > cred.log
  cat cred.log

  expected="capability[]=authtype
capability[]=state
authtype=Multistage
credential=bazquux
protocol=http
host=example.com
state[]=lfstest:state2"

  [ "$expected" = "$(cat cred.log)" ]
)
end_test

NETRCFILES=".netrc"
if [ "$IS_WINDOWS" -eq 1 ]; then
  NETRCFILES+=" _netrc"
fi

for netrcfile in $NETRCFILES; do
  begin_test "credentials from netrc ($netrcfile)"
  (
    set -e

    printf "machine localhost\nlogin netrcuser\npassword netrcpass\n" >"$HOME/$netrcfile"
    echo $HOME
    echo "GITSERVER $GITSERVER"
    cat "$HOME/$netrcfile"

    # prevent prompts on Windows particularly
    export SSH_ASKPASS=

    reponame="netrctest-$netrcfile"
    setup_remote_repo "$reponame"

    clone_repo "$reponame" "${reponame}-assert"

    # Need a remote named "localhost" or 127.0.0.1 in netrc will interfere with the other auth
    git remote add "netrc" "$(echo $GITSERVER | sed s/127.0.0.1/localhost/)/netrctest"
    git lfs env

    git lfs track "*.dat"
    echo "push a" > a.dat
    git add .gitattributes a.dat
    git commit -m "add a.dat"

    GIT_TRACE=1 git lfs push netrc main 2>&1 | tee push.log
    grep "Uploading LFS objects: 100% (1/1), 7 B" push.log
    echo "any netrc credential calls:"
    [ 4 -eq "$(grep -c "netrc: git credential" push.log)" ]

    echo "any netrc credential fills:"
    [ 2 -eq "$(grep -c "netrc: git credential fill" push.log)" ]

    echo "any netrc credential approvals:"
    [ 2 -eq "$(grep -c "netrc: git credential approve" push.log)" ]
  )
  end_test
done

begin_test "credentials from netrc with unknown keyword"
(
  set -e

  printf "machine localhost\nlogin netrcuser\nnot-a-key something\npassword netrcpass\n" >"$HOME/.netrc"
  echo $HOME
  echo "GITSERVER $GITSERVER"
  cat "$HOME/.netrc"

  # prevent prompts on Windows particularly
  export SSH_ASKPASS=

  reponame="netrctest"
  setup_remote_repo "$reponame"

  clone_repo "$reponame" repo2

  # Need a remote named "localhost" or 127.0.0.1 in netrc will interfere with the other auth
  git remote add "netrc" "$(echo $GITSERVER | sed s/127.0.0.1/localhost/)/netrctest"
  git lfs env

  git lfs track "*.dat"
  echo "push a" > a.dat
  git add .gitattributes a.dat
  git commit -m "add a.dat"

  GIT_TRACE=1 git lfs push netrc main 2>&1 | tee push.log
  grep "Uploading LFS objects: 100% (1/1), 7 B" push.log
  echo "any netrc credential calls:"
  [ 4 -eq "$(grep -c "netrc: git credential" push.log)" ]

  echo "any netrc credential fills:"
  [ 2 -eq "$(grep -c "netrc: git credential fill" push.log)" ]

  echo "any netrc credential approvals:"
  [ 2 -eq "$(grep -c "netrc: git credential approve" push.log)" ]
)
end_test

begin_test "credentials from netrc with bad password"
(
  set -e

  printf "machine localhost\nlogin netrcuser\npassword badpass\n" >"$HOME/.netrc"
  echo $HOME
  echo "GITSERVER $GITSERVER"
  cat "$HOME/.netrc"

  # prevent prompts on Windows particularly
  export SSH_ASKPASS=

  reponame="netrctest"
  setup_remote_repo "$reponame"

  clone_repo "$reponame" repo3

  # Need a remote named "localhost" or 127.0.0.1 in netrc will interfere with the other auth
  git remote add "netrc" "$(echo $GITSERVER | sed s/127.0.0.1/localhost/)/netrctest"
  git lfs env

  git lfs track "*.dat"
  echo "push a" > a.dat
  git add .gitattributes a.dat
  git commit -m "add a.dat"

  git push netrc main 2>&1 | tee push.log
  [ 0 -eq "$(grep -c "Uploading LFS objects: 100% (1/1), 7 B" push.log)" ]
)
end_test

begin_test "credentials with bad netrc creds will retry"
(
  set -e

  printf "machine localhost\nlogin netrcuser\npassword badpassretry\n" >"$HOME/.netrc"
  echo $HOME
  echo "GITSERVER $GITSERVER"
  cat "$HOME/.netrc"

  # prevent prompts on Windows particularly
  export SSH_ASKPASS=

  # ensure we provide the correct creds through ASKPASS so we can fall back
  # when .netrc fails
  export LFS_ASKPASS_USERNAME="netrcuser"
  export LFS_ASKPASS_PASSWORD="netrcpass"

  reponame="netrctest"
  setup_remote_repo "$reponame"

  clone_repo "$reponame" repo4

  # Need a remote named "localhost" or 127.0.0.1 in netrc will interfere with the other auth
  git remote add "netrc" "$(echo $GITSERVER | sed s/127.0.0.1/localhost/)/netrctest"
  git lfs env

  git lfs track "*.dat"
  echo "push a" > a.dat
  git add .gitattributes a.dat
  git commit -m "add a.dat"

  GIT_TRACE=1 GIT_ASKPASS="lfs-askpass" git push netrc main 2>&1 | tee push.log
  grep -c "Uploading LFS objects: 100% (1/1), 7 B" push.log

  # netrc credentials should be attempted then rejected for the lock request
  echo "netrc credentials attempted:"
  [ 1 -eq "$(grep -c "netrc: git credential fill" push.log)" ]

  echo "netrc credentials rejected:"
  [ 1 -eq "$(grep -c "netrc: git credential reject" push.log)" ]

  # credhelper should then use askpass to find the proper credentials, which
  # should be successful
  echo "askpass credentials attempted:"
  [ 1 -eq "$(grep -c "creds: git credential fill" push.log)" ]

  echo "askpass credentials approved:"
  [ 1 -eq "$(grep -c "creds: git credential approve" push.log)" ]

  # askpass creds should be cached and used for the batch request
  echo "cached credentials used:"
  [ 1 -eq "$(grep -c "creds: git credential cache" push.log)" ]
)
end_test

begin_test "credentials from lfs.url"
(
  set -e

  reponame="requirecreds-lfsurl"
  setup_remote_repo "$reponame"
  clone_repo "$reponame" "$reponame"

  git lfs track "*.dat"
  echo "push a" > a.dat
  git add .gitattributes a.dat
  git commit -m "add a.dat"

  echo "bad push"
  git lfs env
  git lfs push origin main 2>&1 | tee push.log
  grep "Uploading LFS objects:   0% (0/1), 0 B" push.log

  echo "good push"
  gitserverhost=$(echo "$GITSERVER" | cut -d'/' -f3)
  git config lfs.url http://requirecreds:pass@$gitserverhost/$reponame.git/info/lfs
  git lfs env
  GIT_TRACE=1 git lfs push origin main 2>&1 | tee push.log
  # A 401 indicates URL access mode for the /storage endpoint
  # was used instead of for the lfsapi endpoint
  grep "HTTP: 401" push.log
  # Ensure we didn't make a second batch request, which means the request
  # was successfully retried internally
  grep "tq: retrying object" push.log && exit 1
  grep "Uploading LFS objects:   0% (0/1), 0 B" push.log

  echo "bad fetch"
  rm -rf .git/lfs/objects
  git config lfs.url http://$gitserverhost/$reponame.git/info/lfs
  git lfs env
  git lfs fetch --all 2>&1 | tee fetch.log
  grep "Downloading LFS objects:   0% (0/1), 0 B" fetch.log

  echo "good fetch"
  rm -rf .git/lfs/objects
  git config lfs.url http://requirecreds:pass@$gitserverhost/$reponame.git/info/lfs
  git lfs env
  GIT_TRACE=1 git lfs fetch --all 2>&1 | tee fetch.log
  # No 401 should occur as we've already set an access mode for the
  # storage endpoint during the push
  grep "HTTP: 401" fetch.log && exit 1
  git lfs fsck

  echo "good fetch, setting access mode"
  rm -rf .git/lfs/objects
  git config lfs.url http://requirecreds:pass@$gitserverhost/$reponame.git/info/lfs
  git config lfs.http://$gitserverhost/storage/.access "None"
  git lfs env
  GIT_TRACE=1 git lfs fetch --all 2>&1 | tee fetch.log
  # A 401 indicates URL access mode for the /storage endpoint
  # was used instead of for the lfsapi endpoint
  grep "HTTP: 401" fetch.log
  # Ensure we didn't make a second batch request, which means the request
  # was successfully retried internally
  grep "tq: retrying object" fetch.log && exit 1

  git lfs fsck
)
end_test

begin_test "credentials from remote.origin.url"
(
  set -e

  reponame="requirecreds-remoteurl"
  setup_remote_repo "$reponame"
  clone_repo "$reponame" "$reponame"

  git lfs track "*.dat"
  echo "push b" > b.dat
  git add .gitattributes b.dat
  git commit -m "add b.dat"

  echo "bad push"
  git lfs env
  git lfs push origin main 2>&1 | tee push.log
  grep "Uploading LFS objects:   0% (0/1), 0 B" push.log

  echo "good push"
  gitserverhost=$(echo "$GITSERVER" | cut -d'/' -f3)
  git config remote.origin.url http://requirecreds:pass@$gitserverhost/$reponame.git
  git lfs env
  GIT_TRACE=1 git lfs push origin main 2>&1 | tee push.log
  # A 401 indicates URL access mode for the /storage endpoint
  # was used instead of for the lfsapi endpoint
  grep "HTTP: 401" push.log
  # Ensure we didn't make a second batch request, which means the request
  # was successfully retried internally
  grep "tq: retrying object" push.log && exit 1
  grep "Uploading LFS objects: 100% (1/1), 7 B" push.log

  echo "bad fetch"
  rm -rf .git/lfs/objects
  git config remote.origin.url http://$gitserverhost/$reponame.git
  git lfs env
  git lfs fetch --all 2>&1 | tee fetch.log
  # Missing authentication causes `git lfs fetch` to fail before the progress
  # meter is printed to the TTY.

  echo "good fetch"
  rm -rf .git/lfs/objects
  git config remote.origin.url http://requirecreds:pass@$gitserverhost/$reponame.git
  git lfs env
  GIT_TRACE=1 git lfs fetch --all 2>&1 | tee fetch.log
  # No 401 should occur as we've already set an access mode for the
  # storage endpoint during the push
  grep "HTTP: 401" fetch.log && exit 1
  git lfs fsck

  echo "good fetch, setting access mode"
  rm -rf .git/lfs/objects
  git config remote.origin.url http://requirecreds:pass@$gitserverhost/$reponame.git
  git config lfs.http://$gitserverhost/storage/.access "None"
  git lfs env
  GIT_TRACE=1 git lfs fetch --all 2>&1 | tee fetch.log
  # A 401 indicates URL access mode for the /storage endpoint
  # was used instead of for the lfsapi endpoint
  grep "HTTP: 401" fetch.log
  # Ensure we didn't make a second batch request, which means the request
  # was successfully retried internally
  grep "tq: retrying object" fetch.log && exit 1

  git lfs fsck
)
end_test

begin_test "credentials with username but no password in lfs.url"
(
  set -e

  reponame="requirecreds-lfsurl-username"
  setup_remote_repo "$reponame"
  clone_repo "$reponame" "$reponame"

  git config credential.useHttpPath true
  printf ":requirecreds:pass" > "$CREDSDIR/127.0.0.1--$reponame"

  git lfs track "*.dat"
  echo "push c" > c.dat
  git add .gitattributes c.dat
  git commit -m "add c.dat"

  gitserverhost=$(echo "$GITSERVER" | cut -d'/' -f3)
  git config lfs.url "http://requirecreds@$gitserverhost/$reponame.git/info/lfs"
  git lfs env
  GIT_TRACE=1 git lfs push origin main 2>&1 | tee push.log
  # The first request must not send credentials derived from the username
  # in the URL, so the server asks for them with a 401 response rather
  # than rejecting an empty password with a 403 response.
  grep "HTTP: 401" push.log
  grep "HTTP: 403" push.log && exit 1
  [ 1 -eq "$(grep -c "creds: git credential fill" push.log)" ]
  [ 1 -eq "$(grep -c "creds: git credential approve" push.log)" ]
  grep "Uploading LFS objects: 100% (1/1), 7 B" push.log
)
end_test
