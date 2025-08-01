package main

import (
	"context"
	"fmt"
	"log"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"weather-project/proto/weather"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

const (
	maxLatitude  = 90.0
	minLatitude  = -90.0
	maxLongitude = 180.0
	minLongitude = -180.0
	maxTemp      = 60.0
	minTemp      = -90.0
)

func main() {
	botToken := os.Getenv("TELEGRAM_BOT_TOKEN")
	if botToken == "" {
		log.Fatal("TELEGRAM_BOT_TOKEN not set")
	}

	bot, err := tgbotapi.NewBotAPI(botToken)
	if err != nil {
		log.Fatalf("Failed to create bot: %v", err)
	}
	bot.Debug = true
	log.Printf("Authorized on account %s", bot.Self.UserName)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	weatherConn, err := grpc.DialContext(
		ctx,
		"weather-service:50051",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithBlock(),
	)
	if err != nil {
		log.Fatalf("Failed to connect to weather-service: %v", err)
	}
	defer weatherConn.Close()

	importerConn, err := grpc.DialContext(
		ctx,
		"importer:50052",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithBlock(),
	)
	if err != nil {
		log.Fatalf("Failed to connect to importer: %v", err)
	}
	defer importerConn.Close()

	weatherClient := weather.NewWeatherServiceClient(weatherConn)
	importerClient := weather.NewImporterServiceClient(importerConn)

	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60
	updates := bot.GetUpdatesChan(u)

	log.Println("Bot started and ready to handle updates")

	for update := range updates {
		if update.Message == nil || !update.Message.IsCommand() {
			continue
		}

		msg := tgbotapi.NewMessage(update.Message.Chat.ID, "")
		msg.ParseMode = tgbotapi.ModeMarkdown

		switch update.Message.Command() {
		case "weather":
			handleWeatherCommand(
				update.Message,
				bot,
				weatherClient,
				importerClient,
				msg,
			)

		case "start":
			msg.Text = "Привет! Я бот погоды.\n\n" +
				"*Используй:*\n" +
				"`/weather <широта> <долгота>` - текущая погода\n" +
				"Пример: `/weather 55.75 37.61`"
			sendMessage(bot, msg)

		default:
			msg.Text = "Неизвестная команда. Доступные команды:\n" +
				"`/weather` - текущая погода\n" +
				"`/start` - справка"
			sendMessage(bot, msg)
		}
	}
}

func handleWeatherCommand(
	msg *tgbotapi.Message,
	bot *tgbotapi.BotAPI,
	weatherClient weather.WeatherServiceClient,
	importerClient weather.ImporterServiceClient,
	responseMsg tgbotapi.MessageConfig,
) {
	parts := strings.Fields(msg.Text)
	if len(parts) != 3 {
		responseMsg.Text = "❌ Неверный формат команды.\n" +
			"Используйте: `/weather <широта> <долгота>`\n" +
			"Пример: `/weather 55.75 37.61`"
		sendMessage(bot, responseMsg)
		return
	}

	lat, err := parseCoordinate(parts[1], minLatitude, maxLatitude, "широты")
	if err != nil {
		responseMsg.Text = fmt.Sprintf("❌ Ошибка %s", err)
		sendMessage(bot, responseMsg)
		return
	}

	lon, err := parseCoordinate(parts[2], minLongitude, maxLongitude, "долготы")
	if err != nil {
		responseMsg.Text = fmt.Sprintf("❌ Ошибка %s", err)
		sendMessage(bot, responseMsg)
		return
	}

	if lat == 0 && lon == 0 {
		responseMsg.Text = "⚠️ Проверьте координаты: широта и долгота не могут быть одновременно 0"
		sendMessage(bot, responseMsg)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	resp, err := weatherClient.GetCurrentWeather(ctx, &weather.WeatherRequest{
		Latitude:  float32(lat),
		Longitude: float32(lon),
		ChatId:    msg.Chat.ID,
	})
	if err != nil {
		log.Printf("Weather service error: %v", err)
		responseMsg.Text = "😞 Не удалось получить данные о погоде. Попробуйте позже."
		sendMessage(bot, responseMsg)
		return
	}

	if !isValidTemperature(resp.Temperature) {
		log.Printf("Invalid temperature received: %.2f", resp.Temperature)
		responseMsg.Text = "⚠️ Получены некорректные данные о температуре"
		sendMessage(bot, responseMsg)
		return
	}

	ctxSave, cancelSave := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelSave()

	_, err = importerClient.SaveAndForwardWeather(ctxSave, &weather.WeatherData{
		ChatId:        msg.Chat.ID,
		Latitude:      float32(lat),
		Longitude:     float32(lon),
		Temperature:   resp.Temperature,
		WindSpeed:     resp.WindSpeed,
		WindDirection: resp.WindDirection,
	})
	if err != nil {
		log.Printf("Save error: %v", err)
	}

	responseMsg.Text = fmt.Sprintf(
		"🌤 *Погода в точке* (%.4f, %.4f):\n"+
			"• Температура: *%.1f°C*\n"+
			"• Ветер: *%.1f м/с* (%s)\n"+
			"_(данные обновлены %s)_",
		lat,
		lon,
		resp.Temperature,
		resp.WindSpeed,
		resp.WindDirection,
		time.Now().Format("15:04 02.01.2006"),
	)
	sendMessage(bot, responseMsg)
}

func parseCoordinate(input string, min, max float64, coordName string) (float64, error) {
	value, err := strconv.ParseFloat(input, 64)
	if err != nil {
		return 0, fmt.Errorf("формата %s: введите число", coordName)
	}

	if math.IsNaN(value) {
		return 0, fmt.Errorf("%s: не число", coordName)
	}

	if value < min || value > max {
		return 0, fmt.Errorf("%s: значение должно быть между %.1f и %.1f", coordName, min, max)
	}

	return value, nil
}

func isValidTemperature(temp float32) bool {
	return !math.IsNaN(float64(temp)) && temp >= minTemp && temp <= maxTemp
}

func sendMessage(bot *tgbotapi.BotAPI, msg tgbotapi.MessageConfig) {
	if _, err := bot.Send(msg); err != nil {
		log.Printf("Failed to send message: %v", err)
	}
}
