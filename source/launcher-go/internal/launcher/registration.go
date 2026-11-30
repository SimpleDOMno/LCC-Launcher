package launcher

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const machineIDHashSalt = "HexHaggleFriendsRegistration:v1:"

var machineHashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var testerIDPattern = regexp.MustCompile(`^HH-[A-HJ-NP-Z2-9]{4}$`)

var ErrMachineIDNotImplemented = errors.New("machine ID support is not implemented for this platform")

type Registration struct {
	FriendKey string `json:"key"`
	TesterID  string `json:"tester_id"`
}

type registrationRequest struct {
	MachineHash string `json:"machine_hash"`
	PCName      string `json:"pc_name"`
}

func HashMachineID(machineID string) string {
	sum := sha256.Sum256([]byte(machineIDHashSalt + strings.TrimSpace(machineID)))
	return hex.EncodeToString(sum[:])
}

func machineIDFor(goos string) (string, error) {
	switch goos {
	case "windows":
		return readWindowsMachineID()
	case "linux":
		return readLinuxMachineID()
	case "darwin":
		return "", ErrMachineIDNotImplemented
	default:
		return "", fmt.Errorf("machine ID is unsupported on %s", goos)
	}
}

func MachineID() (string, error) { return machineIDFor(runtime.GOOS) }

func trimID(s string) string { return strings.TrimSpace(s) }

func Register(ctx context.Context, baseURL, pcName, machineHash string, client *http.Client) (Registration, error) {
	if strings.TrimSpace(pcName) == "" || len(pcName) > 100 {
		return Registration{}, errors.New("PC name is invalid")
	}
	if !machineHashPattern.MatchString(machineHash) {
		return Registration{}, errors.New("machine hash is invalid")
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	body, err := json.Marshal(registrationRequest{MachineHash: machineHash, PCName: pcName})
	if err != nil {
		return Registration{}, err
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/friends/register"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return Registration{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return Registration{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return Registration{}, fmt.Errorf("registration returned HTTP %d", resp.StatusCode)
	}
	var result Registration
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result); err != nil {
		return Registration{}, fmt.Errorf("registration response was invalid: %w", err)
	}
	if len(result.FriendKey) != 64 || !isLowerHex(result.FriendKey) || !testerIDPattern.MatchString(result.TesterID) {
		return Registration{}, errors.New("registration response contained an invalid tester identity")
	}
	return result, nil
}

func isLowerHex(value string) bool {
	for _, char := range value {
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f')) {
			return false
		}
	}
	return true
}
