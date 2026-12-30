package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/app"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

const bridgeUsage = `acogb [--data DIR] bridge init ROOM_NAME ALIAS NEW_FILE.json [GAME_NAME]
acogb [--data DIR] bridge list
acogb [--data DIR] bridge link ROOM_ID ALIAS NEW_FILE.json
acogb [--data DIR] bridge rotate ROOM_ID ALIAS NEW_FILE.json
acogb [--data DIR] bridge unlink ROOM_ID ALIAS

외부 봇 HTTP API · External bot HTTP API
init    첫 방을 열고 연결 파일을 만듭니다. 게임 이름은 선택 사항입니다. / Start the first room with an optional game.
list    방 ID와 연결 상태를 JSON으로 표시합니다. / List rooms and connections as JSON.
link    채널을 연결하고 전용 키를 새 파일에 저장합니다. / Link one channel and save its key in a new private file.
rotate  기존 키를 즉시 교체합니다. / Replace the key immediately.
unlink  키, 참여 동의, 미처리 대화와 미발송 공지를 삭제합니다. / Revoke access and delete consent, pending chat and notices.
채팅방마다 다른 별칭과 파일을 사용하세요. / Use a distinct alias and file for each chat.`

func runBridge(ctx context.Context, root string, args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(bridgeUsage)
		return nil
	}
	verb := args[0]
	valid := false
	switch verb {
	case "init":
		valid = (len(args) == 4 || len(args) == 5 && core.ValidName(args[4])) && core.ValidName(args[1]) && core.ValidID.MatchString(args[2])
	case "list":
		valid = len(args) == 1
	case "link", "rotate", "unlink":
		want := 4
		if verb == "unlink" {
			want = 3
		}
		valid = len(args) == want && core.ValidID.MatchString(args[1]) && core.ValidID.MatchString(args[2])
	}
	if !valid {
		fmt.Fprintln(os.Stderr, bridgeUsage)
		return core.ErrInvalid
	}
	s, err := ensureDaemon(ctx, root)
	if err != nil {
		return err
	}
	if verb == "list" {
		var info app.BridgeInfo
		if err = s.request(ctx, "bridge", nil, &info); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(info)
	}
	if verb == "unlink" {
		return s.request(ctx, "bridge/unlink", map[string]string{"room": args[1], "channel": args[2]}, nil)
	}
	if verb == "init" {
		req := app.BridgeKeyRequest{RoomName: args[1], Channel: args[2]}
		if len(args) == 5 {
			req.GameName = args[4]
		}
		if err = saveBridgeKey(ctx, s, req, args[3]); err != nil {
			return err
		}
		fmt.Println("로컬 방 시작 완료 · Room started. acogb open → AI, hosting · !join → !agree")
		return nil
	}
	req := app.BridgeKeyRequest{Room: args[1], Channel: args[2], Rotate: verb == "rotate", Attach: verb == "link"}
	return saveBridgeKey(ctx, s, req, args[3])
}

// Reserve the destination before rotating a working key. Credentials never
// appear in shell arguments, terminal output or the daemon's list endpoint.
func saveBridgeKey(ctx context.Context, s session, req app.BridgeKeyRequest, path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		fmt.Fprintln(os.Stderr, "저장할 새 파일 경로를 지정하세요. / Choose a new writable file.")
		return core.ErrInvalid
	}
	saved := false
	defer func() {
		if !saved {
			_ = os.Remove(path)
		}
	}()
	var cred app.BridgeCredential
	if err = s.request(ctx, "bridge/key", req, &cred); err != nil {
		_ = f.Close()
		if errors.Is(err, core.ErrChanged) {
			fmt.Fprintln(os.Stderr, "bridge list로 발급 상태를 확인하세요. / Check the key state with bridge list.")
		}
		return err
	}
	err = json.NewEncoder(f).Encode(cred)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "저장 실패. 다른 경로로 bridge rotate를 실행하세요. / Save failed. Run bridge rotate with a different path.")
		return err
	}
	saved = true
	fmt.Println("연결 정보 저장 완료 · Keep the credential file private.", cred.URL)
	return nil
}
