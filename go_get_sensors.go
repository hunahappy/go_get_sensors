package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"periph.io/x/conn/v3/i2c"
	"periph.io/x/conn/v3/i2c/i2creg"
	"periph.io/x/host/v3"
)

const (
	AHT20_ADDR  = 0x38
	BH1750_ADDR = 0x23

	// PostgreSQL 연결 정보
	PG_CONN  = "postgres://sp:sp_password@127.0.0.1:5432/spdb"
	LCD_ADDR = 0x27 // 보통 0x27, 0x3F 등
)

func main() {
	hostname, err := os.Hostname()
	if err != nil {
		fmt.Println("호스트 이름 가져오기 실패:", err)
		return
	}

	i2c_number := "/dev/i2c-0"
	if hostname == "orangepi4pro" {
		i2c_number = "/dev/i2c-2"
	}

	//periph 초기화
	if _, err := host.Init(); err != nil {
		log.Println("periph 초기화 실패:", err)
	}

	// I2C 버스 열기
	bus, err := i2creg.Open(i2c_number)
	if err != nil {
		errMsg := fmt.Sprintf("I2C 버스 열기 실패: %v", err)
		log.Println(errMsg)
		sendTelegramMessage(errMsg) // 텔레그램으로 알림
	}
	defer bus.Close()

	// 센서 구조체
	aht20 := &i2c.Dev{Addr: AHT20_ADDR, Bus: bus}
	bh1750 := &i2c.Dev{Addr: BH1750_ADDR, Bus: bus}

	// PostgreSQL 연결 (pgxpool)
	ctx := context.Background()
	dbpool, err := pgxpool.New(ctx, PG_CONN)
	if err != nil {
		errMsg := fmt.Sprintf("DB 연결 실패: %v", err)
		log.Println(errMsg)
		sendTelegramMessage(errMsg) // 텔레그램으로 알림
	}
	defer dbpool.Close()

	// --- AHT20 읽기 ---
	temperature, humidity, err := readAHT20(aht20)
	if err != nil {
		errMsg := fmt.Sprintf("AHT20 읽기 오류: %v", err)
		log.Println(errMsg)
		sendTelegramMessage(errMsg) // 텔레그램으로 알림
		temperature = 0
		humidity = 0
	}

	// --- BH1750 읽기 ---
	lux, err := readBH1750(bh1750)
	if err != nil {
		errMsg := fmt.Sprintf("BH1750 읽기 오류: %v", err)
		log.Println(errMsg)
		sendTelegramMessage(errMsg) // 텔레그램으로 알림
		lux = 0
	}

	// --- DB에 저장 ---
	data := map[string]float64{
		"온도": temperature,
		"습도": humidity,
		"조도": lux,
	}

	if err := insertSensorData(ctx, dbpool, data, ""); err != nil {
		errMsg := fmt.Sprintf("DB 저장 오류: %v", err)
		log.Println(errMsg)
		sendTelegramMessage(errMsg) // 텔레그램으로 알림
	}

	// b, _ := json.MarshalIndent(data, "", "  ")
	// fmt.Println(string(b))
}

// -------------------- AHT20 읽기 --------------------
func readAHT20(dev *i2c.Dev) (float64, float64, error) {
	cmd := []byte{0xAC, 0x33, 0x00}
	buf := make([]byte, 6)

	if err := dev.Tx(cmd, buf); err != nil {
		return 0, 0, err
	}

	rawHumidity := uint32(buf[1])<<12 | uint32(buf[2])<<4 | uint32(buf[3]>>4)
	rawTemp := uint32(buf[3]&0x0F)<<16 | uint32(buf[4])<<8 | uint32(buf[5])

	humidity := float64(rawHumidity) * 100 / 1048576
	temperature := float64(rawTemp)*200/1048576 - 50

	humidity = math.Round(humidity*100) / 100
	temperature = math.Round(temperature*100) / 100

	return temperature, humidity, nil
}

// -------------------- BH1750 읽기 --------------------
func readBH1750(dev *i2c.Dev) (float64, error) {
	cmd := []byte{0x10} // Continuously H-Resolution Mode
	if err := dev.Tx(cmd, nil); err != nil {
		return 0, err
	}

	time.Sleep(180 * time.Millisecond)

	buf := make([]byte, 2)
	if err := dev.Tx(nil, buf); err != nil {
		return 0, err
	}

	raw := uint16(buf[0])<<8 | uint16(buf[1])
	lux := float64(raw) / 1.2

	lux = math.Round(lux*100) / 100

	return lux, nil
}

// -------------------- DB 저장 --------------------
func insertSensorData(ctx context.Context, pool *pgxpool.Pool, data map[string]float64, note string) error {
	jsonData, err := json.Marshal(data)
	if err != nil {
		return err
	}

	query := `INSERT INTO "센서데이터" ("데이터", "비고") VALUES ($1, $2)`
	_, err = pool.Exec(ctx, query, jsonData, note)
	return err
}

// 텔레그램 메시지 전송 함수
func sendTelegramMessage(message string) {
	botToken := "7986130191:AAGdCi8hmB5-qHPh0sLHULo-G2sA_aQYRRg" // 봇 토큰
	chatID := "8507801778"                                       // 수신 채팅 ID

	if botToken == "" || chatID == "" {
		log.Println("텔레그램 환경변수가 설정되지 않음")
		return
	}

	url := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", botToken)

	body := map[string]string{
		"chat_id": chatID,
		"text":    message,
	}
	jsonBody, _ := json.Marshal(body)

	resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonBody))
	if err != nil {
		log.Println("텔레그램 메시지 전송 실패:", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		log.Println("텔레그램 메시지 전송 실패, 상태 코드:", resp.StatusCode)
	}
}
