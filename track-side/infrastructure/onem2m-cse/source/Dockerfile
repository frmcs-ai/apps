FROM python:3.12-slim

WORKDIR /app

# Install Python dependencies first (better layer caching)
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

# Copy the application source
COPY . .

EXPOSE 8001

# Run the oneM2M CSE (no --reload in containers; schema auto-creates on startup)
CMD ["uvicorn", "run:app", "--host", "0.0.0.0", "--port", "8001"]
