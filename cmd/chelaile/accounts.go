package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/holll/chelaile-open/internal/accounts"
	"golang.org/x/term"
)

func openAccounts() (*accounts.Store, error) {
	path := os.Getenv("CHELAILE_AUTH_DB")
	if path == "" {
		path = "chelaile-accounts.db"
	}
	store, err := accounts.Open(path)
	if err != nil {
		return nil, fmt.Errorf("打开账户数据库（CHELAILE_AUTH_DB）: %w", err)
	}
	return store, nil
}

func readAdminPassword(input io.Reader, prompts io.Writer) ([]byte, error) {
	if file, ok := input.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		return promptAdminPassword(func() ([]byte, error) { return term.ReadPassword(int(file.Fd())) }, prompts)
	}
	password, err := io.ReadAll(io.LimitReader(input, 1027))
	if err != nil || len(password) >= 1027 {
		clear(password)
		return nil, errors.New("读取管理员密码失败或密码过长")
	}
	line := bytes.TrimSuffix(bytes.TrimSuffix(password, []byte("\n")), []byte("\r"))
	if bytes.ContainsAny(line, "\r\n") {
		clear(password)
		return nil, errors.New("标准输入只接受一行密码")
	}
	return line, nil
}

func promptAdminPassword(read func() ([]byte, error), prompts io.Writer) ([]byte, error) {
	fmt.Fprint(prompts, "输入管理员密码（至少 15 个字符）: ")
	password, err := read()
	fmt.Fprintln(prompts)
	if err != nil {
		clear(password)
		return nil, errors.New("无法读取管理员密码")
	}
	fmt.Fprint(prompts, "再次输入密码: ")
	confirmation, err := read()
	fmt.Fprintln(prompts)
	defer clear(confirmation)
	if err != nil || !bytes.Equal(password, confirmation) {
		clear(password)
		if err != nil {
			return nil, errors.New("无法读取确认密码")
		}
		return nil, errors.New("两次输入的密码不一致，未修改账号")
	}
	return password, nil
}

func setAdminPassword(username string, input io.Reader, prompts io.Writer, reset bool) error {
	password, err := readAdminPassword(input, prompts)
	if err != nil {
		return err
	}
	defer clear(password)
	store, err := openAccounts()
	if err != nil {
		return err
	}
	defer store.Close()
	if reset {
		if err := store.ResetAdminPassword(username, string(password)); err != nil {
			if errors.Is(err, accounts.ErrForbidden) {
				return errors.New("找不到已初始化的管理员账号")
			}
			return fmt.Errorf("重置管理员密码失败: %w", err)
		}
		fmt.Println("已重置管理员密码，旧会话已失效")
		return nil
	}
	user, err := store.BootstrapAdmin(username, string(password))
	if err != nil {
		return fmt.Errorf("初始化管理员失败: %w", err)
	}
	fmt.Printf("已创建管理员 %s\n", user.Username)
	return nil
}
